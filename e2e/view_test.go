package e2e

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// view is a running `tackroom view --foreground`.
type view struct {
	h                      *home
	url, addr, token, csrf string
	output                 func() string
	stop                   func()
}

var viewURL = regexp.MustCompile(`http://(127\.0\.0\.1:\d+)/\?token=(\S+)`)

func (h *home) view(args ...string) *view {
	h.t.Helper()
	cmd := h.command(append([]string{"tackroom", "view", "--foreground", "--addr", "127.0.0.1:0"}, args...)...)
	stdout, err := cmd.StdoutPipe()
	h.must(err)
	h.must(cmd.Start())
	var mu sync.Mutex
	var out bytes.Buffer
	v := &view{h: h, output: func() string { mu.Lock(); defer mu.Unlock(); return out.String() }}
	v.stop = sync.OnceFunc(func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() })
	h.t.Cleanup(v.stop)
	found := make(chan []string, 1)
	go func() {
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			mu.Lock()
			out.WriteString(lines.Text() + "\n")
			mu.Unlock()
			if m := viewURL.FindStringSubmatch(lines.Text()); m != nil {
				select {
				case found <- m:
				default:
				}
			}
		}
	}()
	select {
	case m := <-found:
		v.url, v.addr, v.token = m[0], m[1], m[2]
	case <-time.After(10 * time.Second):
		h.t.Fatalf("view printed no address:\n%s", v.output())
	}
	_, headers, _ := v.request("GET", "/?token="+v.token, "", nil)
	for _, line := range headers.Values("Set-Cookie") {
		if cookie, err := http.ParseSetCookie(line); err == nil && cookie.Name == "tackroom_csrf" {
			v.csrf = cookie.Value
		}
	}
	return v
}

// request sends one request as a browser with these headers would.
func (v *view) request(method, path, body string, headers map[string]string) (int, http.Header, string) {
	v.h.t.Helper()
	req, err := http.NewRequest(method, "http://"+v.addr+path, strings.NewReader(body))
	v.h.must(err)
	for name, value := range headers {
		if name == "Host" {
			req.Host = value
		} else {
			req.Header.Set(name, value)
		}
	}
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	v.h.must(err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	v.h.must(err)
	return resp.StatusCode, resp.Header, string(data)
}

func (v *view) expect(want int, method, path, body string, headers map[string]string) string {
	v.h.t.Helper()
	code, _, got := v.request(method, path, body, headers)
	if code != want {
		v.h.t.Errorf("%s %s with %v: %d, want %d\n%s", method, path, headers, code, want, got)
	}
	return got
}

// page is what the view's own page sends.
func (v *view) page(extra ...string) map[string]string {
	headers := map[string]string{"Origin": "http://" + v.addr, "Cookie": "tackroom_session=" + v.token + "; tackroom_csrf=" + v.csrf, "X-Tackroom-CSRF": v.csrf}
	for i := 0; i < len(extra); i += 2 {
		headers[extra[i]] = extra[i+1]
	}
	return headers
}

func TestViewAccess(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	v := h.view("--no-open", "--secure-cookie")
	enable := func() string {
		revision, _ := parseJSON(t, "state", v.expect(200, "GET", "/api/state", "", v.page())).at("revision").v.(string)
		return `{"layer": "shared", "expected_revision": "` + revision + `", "operations": [{"op": "set", "path": "/agents/claude/enabled", "value": false}]}`
	}
	body := enable()
	h.unchanged(".agents", func() {
		v.expect(403, "PATCH", "/api/config", body, v.page("X-Tackroom-CSRF", ""))
		v.expect(403, "PATCH", "/api/config", body, v.page("Origin", "https://evil.example"))
		v.expect(403, "PATCH", "/api/config", body, v.page("Origin", ""))
	})
	v.expect(200, "PATCH", "/api/config", body, v.page())
	h.fileHas(root, "enabled: false")

	// Behind an HTTPS proxy the session cookie and the origin both count.
	proxied := func(extra ...string) map[string]string {
		return v.page(append([]string{"Host", "box.example.ts.net", "Origin", "https://box.example.ts.net"}, extra...)...)
	}
	v.expect(200, "GET", "/api/state", "", proxied())
	v.expect(200, "GET", "/api/state", "", proxied("Origin", "", "Referer", "https://box.example.ts.net/tackroom/"))
	v.expect(200, "GET", "/api/state", "", proxied("Origin", ""))
	v.expect(403, "GET", "/api/state", "", proxied("Origin", "https://other.example.ts.net"))
	v.expect(401, "GET", "/api/state", "", proxied("Cookie", ""))
	v.expect(401, "GET", "/api/inventory", "", proxied("Cookie", ""))
	v.expect(401, "GET", "/", "", proxied("Cookie", ""))
	// A page from before a restart gets the new CSRF secret.
	_, headers, _ := v.request("GET", "/", "", v.page("Cookie", "tackroom_session="+v.token+"; tackroom_csrf=stale"))
	contains(t, "cookies", strings.Join(headers.Values("Set-Cookie"), "\n"), "tackroom_csrf="+v.csrf)

	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.1:0", "[::]:0"} {
		h.fail([]string{"view", "--foreground", "--no-open", "--addr", addr}, "loopback")
	}
}

func TestViewEditsTheConfig(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "# mine\nfuture_key: keep\nmcp_servers:\n  - {name: secret, enabled: false, command: x, env: {TOKEN: real-value}}\nui:\n  links:\n    - {name: Usage, url: /usage}\n")
	h.write(".agents/tackroom.local.yaml", "ui:\n  links:\n    - name: Usage\n      url: /local\n")
	h.must(os.Chmod(h.path(root), 0o600))
	v := h.view("--no-open")
	state := func(layer string) value {
		return parseJSON(t, "state", v.expect(200, "GET", "/api/state?layer="+layer, "", v.page()))
	}
	contains(t, "raw YAML", state("shared").String(), "real-value", "future_key: keep")
	lacks(t, "typed config", state("shared").at("typed_config").String(), "real-value")
	state("effective").at("effective_ui", "Links", 0, "URL").is("/local")

	// Another program's edit shows on the next request, and a save based on
	// what was there before is refused.
	stale := state("shared").at("revision").String()
	h.write(root, "# from outside\n"+h.read(root))
	contains(t, "state", state("shared").String(), "from outside")
	save := func(revision, yaml string) (int, string) {
		code, _, body := v.request("PUT", "/api/config/raw", `{"layer": "shared", "expected_revision": `+revision+`, "raw_yaml": `+value{t, yaml}.String()+`}`, v.page())
		return code, body
	}
	h.unchanged(".agents", func() {
		if code, _ := save(stale, "version: 1\n"); code != 409 {
			t.Errorf("a stale save: %d, want 409", code)
		}
		if code, body := save(state("shared").at("revision").String(), "version: ["); code != 400 && code != 422 {
			t.Errorf("invalid YAML: %d %s", code, body)
		}
	})

	// Of two saves at once from the same revision, one wins.
	for range 10 {
		revision, base := state("shared").at("revision").String(), h.read(root)
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() { codes[i], _ = save(revision, base+"# "+string(rune('a'+i))+"\n") })
		}
		wg.Wait()
		if codes[0]+codes[1] != 200+409 {
			t.Fatalf("two saves at once: %v, want 200 and 409", codes)
		}
	}
	if info, err := os.Stat(h.path(root)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v (%v), want 0600", info.Mode().Perm(), err)
	}

	before := h.read(root)
	revision := state("local").at("revision").String()
	v.expect(200, "PATCH", "/api/config", `{"layer": "local", "expected_revision": `+revision+`, "operations": [{"op": "set", "path": "/ui/links/0/url", "value": "/dash"}]}`, v.page())
	h.fileHas(".agents/tackroom.local.yaml", "/dash")
	h.fileIs(root, before)
}

// The matrix the view and `config inventory` draw: every state a cell can have.
func TestInventory(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex", "pi", "qwen")
	h.configure("claude,codex,pi,droid,qwen-code", "mcp_servers:\n  - {name: everywhere, enabled: true, command: a}\n  - {name: claude-only, enabled: true, command: b, agents: [claude]}\n  - {name: parked, enabled: false, command: c}\nhooks:\n  - {name: on-stop, enabled: true, event: Stop, command: d}\n")
	h.replace(root, "name: codex\n    enabled: true", "name: codex\n    enabled: false")
	h.replace(root, "    agent_root: ~/.pi/agent/agents\n", "")
	for _, name := range []string{"alpha", "beta", "gamma", "delta", "delta-two"} {
		h.skill(".agents/skills/"+name, "")
	}
	for _, name := range []string{"reviewer", "builder", "judge"} {
		h.write(".agents/agents/"+name+".md", sharedRoles[name])
	}
	h.ok("sync")
	h.remove(".claude/skills/beta")
	h.symlink(h.path("elsewhere"), ".claude/skills/beta")
	h.remove(".claude/skills/gamma")
	h.remove(".claude/skills/delta-two")
	h.skill(".claude/skills/delta-two", "Mine.")
	h.skill(".claude/skills/foreign", "")
	h.skill(".pi/agent/skills/foreign", "")
	h.mkdir(".claude/skills/.system")
	h.remove(".claude/agents/judge.md")
	h.write(".claude/agents/builder.md", "---\nname: builder\ndescription: Mine\n---\n\nx\n")
	h.write(".qwen/settings.json", "{broken")

	v := h.view("--no-open")
	inv := parseJSON(t, "inventory", v.expect(200, "GET", "/api/inventory", "", v.page()))
	h.ok("config", "inventory").json().at("skills").is(inv.at("skills").v)
	for path, want := range map[string]string{
		"skills/alpha/claude": "ok", "skills/alpha/pi": "ok", "skills/alpha/droid": "absent", "skills/alpha/qwen-code": "error", "skills/alpha/codex": "",
		"skills/beta/claude": "drift", "skills/gamma/claude": "missing", "skills/delta-two/claude": "conflict", "skills/delta/claude": "ok",
		"roles/reviewer/claude": "ok", "roles/judge/claude": "missing", "roles/builder/claude": "conflict", "roles/reviewer/pi": "unsupported",
		"mcp/everywhere/claude": "ok", "mcp/claude-only/pi": "off", "mcp/parked/claude": "disabled", "hooks/on-stop/claude": "ok", "hooks/on-stop/pi": "unsupported",
	} {
		part := strings.Split(path, "/")
		if got, _ := inv.at(part[0], part[1], "states", part[2]).v.(string); got != want {
			t.Errorf("%s is %q, want %q", path, got, want)
		}
	}
	inv.at("skills", "alpha", "origin").is("local")
	inv.at("skills", "alpha", "description").is("The alpha skill.")
	inv.at("agents", "codex", "enabled").is(false)
	inv.at("agents", "codex", "inspected").is(false)
	inv.at("agents", "claude", "counts", "missing").is(1)
	inv.at("unmanaged", "foreign", "agents").is([]string{"claude", "pi"})
}

// The address is printed; a browser opens only on the machine someone sits at.
func TestViewOpensABrowser(t *testing.T) {
	t.Parallel()
	seeded := func(env ...string) *home {
		h := newHome(t, "claude")
		h.configure("claude", "")
		h.env = env
		for _, name := range []string{"open", "xdg-open"} {
			h.script("bin/"+name, "#!/bin/sh\necho \"$1\" > \"$HOME/opened\"\n")
		}
		return h
	}
	h := seeded()
	v := h.view()
	waitFor(t, "the browser", func() bool { return h.exists("opened") && h.read("opened") != "" })
	h.fileIs("opened", v.url+"\n")
	waitFor(t, "the browser notice", func() bool { return strings.Contains(v.output(), "default browser") })

	h = seeded()
	h.view("--no-open")
	h.missing("opened")

	h = seeded("SSH_CONNECTION=10.0.0.5 51234 10.0.0.9 22")
	v = h.view()
	_, port, _ := net.SplitHostPort(v.addr)
	waitFor(t, "the tunnel command", func() bool {
		return strings.Contains(v.output(), "ssh -L "+port+":localhost:"+port+" e2e@10.0.0.9")
	})
	h.missing("opened")
	v.stop()
	v = h.view("--ssh-host", "me@box")
	_, port, _ = net.SplitHostPort(v.addr)
	waitFor(t, "the tunnel command", func() bool {
		return strings.Contains(v.output(), "ssh -L "+port+":localhost:"+port+" me@box")
	})
}

func TestViewToken(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	file := h.path("secrets/token")
	h.mkdir("secrets")
	first := h.view("--no-open", "--token-file", file)
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("token file mode %v (%v), want 0600", info.Mode().Perm(), err)
	}
	first.stop()
	token, _ := url.QueryUnescape(first.token)
	if got := strings.TrimSpace(h.read("secrets/token")); got != token {
		t.Errorf("token file holds %q, the address %q", got, token)
	}
	if again := h.view("--no-open", "--token-file", file); again.token != first.token {
		t.Errorf("the token changed over a restart: %q, %q", first.token, again.token)
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Errorf("%s did not come", what)
}
