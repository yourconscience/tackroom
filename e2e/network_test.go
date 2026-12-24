package e2e

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// internet answers for the hosts tackroom talks to. The binary reaches it
// through HTTPS_PROXY and trusts it through SSL_CERT_FILE, so nothing leaves
// this machine.
type internet struct {
	mu       sync.Mutex
	routes   map[string]string // "host/path" to a JSON body
	requests []string
}

func (n *internet) set(route, body string) { n.mu.Lock(); defer n.mu.Unlock(); n.routes[route] = body }

func (n *internet) seen() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := strings.Join(n.requests, "\n")
	n.requests = nil
	return out
}

func (n *internet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	n.mu.Lock()
	defer n.mu.Unlock()
	route := r.Host + r.URL.Path
	n.requests = append(n.requests, fmt.Sprintf("%s %s?%s %s %d bytes", r.Method, route, r.URL.RawQuery, r.Header.Get("Authorization"), len(body)))
	answer, ok := n.routes[route]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = io.WriteString(w, answer)
}

func (h *home) internet() *internet {
	h.t.Helper()
	skipOn(h.t, "darwin", "Go on macOS trusts the system's certificates only, not SSL_CERT_FILE")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	h.must(err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		DNSNames: []string{"registry.npmjs.org", "pypi.org", "api.osv.dev", "skills.sh", "api.openai.com"}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	h.must(err)
	h.write("ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))

	n := &internet{routes: map[string]string{}}
	site := httptest.NewUnstartedServer(n)
	site.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	site.StartTLS()
	h.t.Cleanup(site.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to, err := net.Dial("tcp", site.Listener.Addr().String())
		if r.Method != http.MethodConnect || err != nil {
			http.Error(w, "CONNECT only", http.StatusBadGateway)
			return
		}
		from, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			to.Close()
			return
		}
		_, _ = io.WriteString(from, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(to, from); to.Close() }()
		_, _ = io.Copy(from, to)
		from.Close()
	}))
	h.t.Cleanup(proxy.Close)
	h.env = append(h.env, "HTTPS_PROXY="+proxy.URL, "SSL_CERT_FILE="+h.path("ca.pem"))
	return n
}

func daysAgo(days int) string { return time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339) }

// An exact package version waits until it is 72 hours old, unless an advisory
// names it as a security fix.
func TestPackageCooldown(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	net := h.internet()
	npm := func(days int) { net.set("registry.npmjs.org/fresh-mcp", `{"time": {"1.0.0": "`+daysAgo(days)+`"}}`) }
	h.configure("claude", "mcp_servers:\n  - {name: fresh, enabled: true, command: npx, args: [-y, fresh-mcp@1.0.0]}\n  - {name: old, enabled: true, command: uvx, args: [old-mcp==2.0.0]}\n")
	net.set("pypi.org/pypi/old-mcp/2.0.0/json", `{"urls": [{"upload_time_iso_8601": "`+daysAgo(30)+`"}]}`)
	net.set("api.osv.dev/v1/query", `{}`)
	npm(1)
	h.ok("sync").has("cooldown")
	h.json(".claude.json").at("mcpServers", "old", "command").is("uvx")
	h.json(".claude.json").at("mcpServers", "fresh").is(nil)
	h.ok("status", "--exit-code").has("fresh", "--allow-fresh")
	net.set("api.osv.dev/v1/query", `{"vulns": [{"id": "CVE-1", "aliases": ["GHSA-test"], "affected": [{"package": {"name": "fresh-mcp", "ecosystem": "npm"}, "ranges": [{"events": [{"fixed": "1.0.0"}]}]}]}]}`)
	h.ok("sync").has("security fix: GHSA-test")
	h.json(".claude.json").at("mcpServers", "fresh", "command").is("npx")
}

func TestPackageAge(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	net := h.internet()
	h.configure("claude", `mcp_servers:
  - {name: a, enabled: true, command: uvx, args: [--from, some-pkg@1.2.3, some-command]}
  - {name: b, enabled: true, command: uv, args: [tool, install, --upgrade, ruff==0.15.12]}
  - {name: c, enabled: true, command: npm, args: [install, pkg-one@1.0.0, "@scope/pkg-two@2.0.0"]}
  - {name: d, enabled: true, command: pnpm, args: [dlx, create-vue@1.0.0, my-app]}
  - {name: e, enabled: true, command: npm, args: [install, -g, "@openai/codex"]}
`)
	h.write(".agents/skills/sample/SKILL.md", "---\nname: sample\ndescription: x\n---\n\nuv tool install rdt-cli\n\npnpm add @scope/pkg@1.2.3\n")
	npm := map[string]string{"pkg-one": "1.0.0", "@scope/pkg-two": "2.0.0", "create-vue": "1.0.0", "@scope/pkg": "1.2.3"}
	for name, version := range npm {
		net.set("registry.npmjs.org/"+name, `{"dist-tags": {"latest": "`+version+`"}, "time": {"`+version+`": "`+daysAgo(4)+`"}}`)
	}
	for _, release := range []string{"some-pkg/1.2.3", "ruff/0.15.12"} {
		net.set("pypi.org/pypi/"+release+"/json", `{"urls": [{"upload_time_iso_8601": "`+daysAgo(4)+`"}]}`)
	}
	rdt := func(days int) {
		net.set("pypi.org/pypi/rdt-cli/json", `{"info": {"version": "3.0.0"}, "releases": {"3.0.0": [{"upload_time_iso_8601": "`+daysAgo(days)+`"}]}}`)
	}
	rdt(4)
	h.ok("doctor", "deps").has("package-age exception")
	asked := net.seen()
	contains(t, "requests", asked, "some-pkg/1.2.3", "ruff/0.15.12", "npmjs.org/pkg-one", "@scope/pkg-two", "create-vue", "rdt-cli/json", "npmjs.org/@scope/pkg?")
	lacks(t, "requests", asked, "my-app", "some-command", "openai/codex")
	rdt(2)
	h.fail(args("doctor deps"), "rdt-cli", "newer than 3 days")
	net.seen()
	h.ok("doctor", "deps", "--skip-package-age").has("skipped")
	if asked := net.seen(); asked != "" {
		t.Errorf("--skip-package-age still asked:\n%s", asked)
	}
	h.env = nil // no registry answers
	h.fail(args("doctor deps"), "registry lookup failed")
}

func TestSkillSearch(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	net := h.internet()
	h.configure("claude", "")
	net.set("skills.sh/api/search", `{"skills": [{"name": "tdd", "source": "mattpocock/skills", "installs": 100}, {"name": "tdd", "source": "someone/else", "installs": 500},
		{"name": "grill-me", "source": "mattpocock/skills", "installs": 900}, {"name": "docs", "source": "mintlify/bun.com/docs", "installs": 9999}]}`)
	found := h.ok("skill", "sources", "search", "tdd", "--json").json()
	found.at(0).is(map[string]any{"repo": "mattpocock/skills", "installs": 1000, "skills": []string{"grill-me", "tdd"}})
	if found.len() != 2 {
		t.Errorf("found %s, want two sources", found)
	}
	contains(t, "request", net.seen(), "skills.sh/api/search?limit=50&q=tdd")
}

func TestPublish(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	net := h.internet()
	h.env = append(h.env, "OPENAI_API_KEY=sk-test")
	h.configure("claude", "publish_targets:\n  - {name: t1, kind: openai-skills, enabled: true, skills: [sample]}\n  - {name: parked, kind: openai-skills, enabled: false, skills: [sample]}\n")
	h.write(".agents/skills/sample/references/a.md", "v1\n")
	h.unchanged(".", func() { h.ok("publish", "--dry-run").has("dry-run", "2 files") })
	if asked := net.seen(); asked != "" {
		t.Errorf("a dry run asked:\n%s", asked)
	}
	h.unchanged(".", func() {
		net.set("api.openai.com/v1/skills", `{}`)
		h.fail(args("publish --yes"), "missing skill_id or version")
		h.runInput("n\n", "publish")
		h.fail(args("publish --yes --target parked"), "parked")
		h.fail(args("publish --yes --target nope"), "nope")
	})
	net.seen()
	net.set("api.openai.com/v1/skills", `{"id": "skill_x", "version": 1}`)
	h.ok("publish", "--yes")
	contains(t, "requests", net.seen(), "POST api.openai.com/v1/skills? Bearer sk-test")
	h.fileHas(".agents/tackroom.lock", "skill_x", `version: "1"`)
	h.ok("publish", "--yes").has("up to date")
	if asked := net.seen(); asked != "" {
		t.Errorf("unchanged content was uploaded:\n%s", asked)
	}
	h.write(".agents/skills/sample/references/a.md", "v2\n")
	net.set("api.openai.com/v1/skills/skill_x/versions", `{"skill_id": "skill_x", "version": 2}`)
	net.set("api.openai.com/v1/skills/skill_x", `{}`)
	h.ok("publish", "--yes")
	contains(t, "requests", net.seen(), "v1/skills/skill_x/versions")
	h.fileHas(".agents/tackroom.lock", `version: "2"`)
	for i := range 501 {
		h.write(fmt.Sprintf(".agents/skills/sample/f%d.txt", i), "x")
	}
	h.fail(args("publish --yes"), "exceeds limit")
}
