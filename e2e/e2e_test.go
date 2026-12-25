// Package e2e checks the built tackroom binary: every check runs it in a
// temporary home and looks at the files it leaves, its output and exit code,
// and, where a harness is installed, at what that harness lists.
//
//	go test ./e2e                            run the checks
//	go test ./e2e -update                    rewrite testdata after an intended change
//	TACKROOM_E2E_REQUIRE=claude,codex go test ./e2e   fail, not skip, without them
package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	// The binary is built by TestMain, which go test cannot see. Importing the
	// package it is made of keeps a cached pass from hiding a change to it.
	_ "github.com/yourconscience/tackroom/internal/app"
)

var update = flag.Bool("update", false, "rewrite the files under testdata")

// tackroomBin is the binary under test, realPath the caller's PATH. No check
// runs anything from realPath except an installed harness it asked for.
var tackroomBin, realPath string

// coverDir collects what the binary covers, for go tool covdata.
var coverDir = os.Getenv("TACKROOM_E2E_COVERDIR")

func TestMain(m *testing.M) {
	flag.Parse()
	os.Exit(buildAndRun(m))
}

func buildAndRun(m *testing.M) int {
	dir, err := os.MkdirTemp("", "tackroom-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	tackroomBin = filepath.Join(dir, "tackroom")
	realPath = os.Getenv("PATH")
	args := []string{"build", "-ldflags", "-X github.com/yourconscience/tackroom/internal/app.Version=1.2.3-e2e", "-o", tackroomBin}
	if coverDir != "" {
		args = append(args, "-cover", "-coverpkg=github.com/yourconscience/tackroom/...")
	}
	if out, err := exec.Command("go", append(args, "../cmd/tackroom")...).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build tackroom: %v\n%s", err, out)
		return 1
	}
	return m.Run()
}

// linkedTools are the only programs of this machine a check can reach. A
// harness, a scheduler or a browser is never among them.
var linkedTools = []string{
	"awk", "cat", "date", "env", "find", "git", "grep", "head", "id", "ls", "mkdir", "ps",
	"readlink", "rm", "sed", "sh", "sleep", "sort", "stat", "tail", "tr", "uname", "wc",
}

// fakeScheduler stands in for crontab, launchctl, systemctl and loginctl: it
// records each call, keeps one crontab in the temporary home and reaches
// nothing else.
const fakeScheduler = `#!/bin/sh
name=${0##*/}
echo "$name $*" >> "$HOME/.scheduler-calls"
case "$name $1" in
"crontab -l") cat "$HOME/.crontab" 2>/dev/null || { echo "no crontab for e2e" >&2; exit 1; } ;;
"crontab -") cat > "$HOME/.crontab" ;;
*) exit 1 ;;
esac
`

// home is one temporary home with its own PATH.
type home struct {
	t    *testing.T
	dir  string
	env  []string // added to every command
	cwd  string
	cron bool // the check installs jobs, into the fake crontab only
}

// newHome returns a home whose PATH holds tackroom, linkedTools and a stub
// for each harness executable. Its path has a space, as a real one can.
func newHome(t *testing.T, harnesses ...string) *home {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &home{t: t, dir: filepath.Join(base, "my home")}
	h.cwd = h.dir
	h.mkdir("bin")
	h.mkdir("tmp")
	h.symlink(tackroomBin, "bin/tackroom")
	for _, tool := range linkedTools {
		if path, err := exec.LookPath(tool); err == nil {
			h.symlink(path, "bin/"+tool)
		}
	}
	for _, name := range []string{"crontab", "launchctl", "systemctl", "loginctl"} {
		h.script("bin/"+name, fakeScheduler)
	}
	// doctor warns without agnix, so a clean config could never exit 0.
	h.script("bin/agnix", "#!/bin/sh\necho '{\"summary\":{},\"diagnostics\":[]}'\n")
	h.stub(harnesses...)
	t.Cleanup(h.checkSchedulerUntouched)
	return h
}

func (h *home) stub(harnesses ...string) {
	for _, name := range harnesses {
		h.script("bin/"+name, "#!/bin/sh\nexit 0\n")
	}
}

// checkSchedulerUntouched fails a check that installed or changed a job.
func (h *home) checkSchedulerUntouched() {
	if h.cron {
		return
	}
	calls, _ := os.ReadFile(h.path(".scheduler-calls"))
	for _, call := range strings.Split(string(calls), "\n") {
		for _, change := range []string{"crontab -", "launchctl boot", "launchctl load", "launchctl kick", "systemctl --user enable", "systemctl --user start", "systemctl --user daemon-reload"} {
			if call == change || change != "crontab -" && strings.HasPrefix(call, change) {
				h.t.Errorf("the scheduler was changed: %s", call)
			}
		}
	}
	for _, dir := range []string{"Library/LaunchAgents", ".config/systemd"} {
		if h.exists(dir) {
			h.t.Errorf("a scheduler unit was written under ~/%s", dir)
		}
	}
}

// path resolves a path relative to the home. An absolute one is kept.
func (h *home) path(rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	return filepath.Join(h.dir, filepath.FromSlash(rel))
}

func (h *home) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *home) mkdir(rel string) { h.t.Helper(); h.must(os.MkdirAll(h.path(rel), 0o755)) }

func (h *home) write(rel, content string) {
	h.t.Helper()
	h.must(os.MkdirAll(filepath.Dir(h.path(rel)), 0o755))
	h.must(os.WriteFile(h.path(rel), []byte(content), 0o644))
}

func (h *home) script(rel, content string) {
	h.t.Helper()
	h.remove(rel) // never write through a link to a real program
	h.write(rel, content)
	h.must(os.Chmod(h.path(rel), 0o755))
}

func (h *home) symlink(target, rel string) {
	h.t.Helper()
	h.must(os.MkdirAll(filepath.Dir(h.path(rel)), 0o755))
	h.must(os.Symlink(target, h.path(rel)))
}

func (h *home) remove(rel string) { h.t.Helper(); h.must(os.RemoveAll(h.path(rel))) }

func (h *home) exists(rel string) bool {
	_, err := os.Lstat(h.path(rel))
	return err == nil
}

func (h *home) read(rel string) string {
	h.t.Helper()
	data, err := os.ReadFile(h.path(rel))
	h.must(err)
	return string(data)
}

func (h *home) replace(rel, old, new string) {
	h.t.Helper()
	before := h.read(rel)
	if !strings.Contains(before, old) {
		h.t.Fatalf("%s does not contain %q:\n%s", rel, old, before)
	}
	h.write(rel, strings.Replace(before, old, new, 1))
}

// glob returns the paths matching pattern, relative to the home.
func (h *home) glob(pattern string) []string {
	h.t.Helper()
	found, err := filepath.Glob(h.path(pattern))
	h.must(err)
	for i := range found {
		found[i], _ = filepath.Rel(h.dir, found[i])
	}
	return found
}

// result is one finished command.
type result struct {
	t        *testing.T
	command  string
	out, err string
	code     int
}

func (h *home) environ() []string {
	env := []string{
		"HOME=" + h.dir, "PATH=" + h.path("bin"), "PWD=" + h.cwd, "TMPDIR=" + h.path("tmp"), "TERM=dumb", "USER=e2e",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=e2e", "GIT_AUTHOR_EMAIL=e2e@example.com", "GIT_COMMITTER_NAME=e2e", "GIT_COMMITTER_EMAIL=e2e@example.com",
		// No check reaches the network: a request that is not to this machine is refused.
		"HTTPS_PROXY=http://127.0.0.1:9", "HTTP_PROXY=http://127.0.0.1:9",
	}
	if coverDir != "" {
		env = append(env, "GOCOVERDIR="+coverDir)
	}
	return append(env, h.env...)
}

func (h *home) command(args ...string) *exec.Cmd {
	cmd := exec.Command(h.path("bin/"+args[0]), args[1:]...)
	cmd.Dir = h.cwd
	cmd.Env = h.environ()
	return cmd
}

// run runs tackroom without input.
func (h *home) run(args ...string) result { h.t.Helper(); return h.runInput("", args...) }

func (h *home) runInput(input string, args ...string) result {
	h.t.Helper()
	return h.exec(input, append([]string{"tackroom"}, args...)...)
}

func (h *home) exec(input string, args ...string) result {
	h.t.Helper()
	cmd := h.command(args...)
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		h.t.Fatalf("%s: %v", strings.Join(args, " "), err)
	}
	return result{t: h.t, command: strings.Join(args, " "), out: stdout.String(), err: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// ok runs tackroom and requires exit 0.
func (h *home) ok(args ...string) result {
	h.t.Helper()
	r := h.run(args...)
	if r.code != 0 {
		h.t.Fatalf("%s: exit %d, want 0\n%s%s", r.command, r.code, r.out, r.err)
	}
	return r
}

// fail runs tackroom and requires exit 1 and each of wants in its output.
func (h *home) fail(args []string, wants ...string) result {
	h.t.Helper()
	r := h.run(args...)
	if r.code != 1 {
		h.t.Fatalf("%s: exit %d, want 1\n%s%s", r.command, r.code, r.out, r.err)
	}
	return r.has(wants...)
}

func args(line string) []string { return strings.Fields(line) }

func (r result) all() string { return r.out + r.err }

// has requires each of wants in the output, whitespace collapsed.
func (r result) has(wants ...string) result {
	r.t.Helper()
	contains(r.t, r.command, r.all(), wants...)
	return r
}

func (r result) hasNot(unwanted ...string) result {
	r.t.Helper()
	lacks(r.t, r.command, r.all(), unwanted...)
	return r
}

func (r result) json() value { r.t.Helper(); return parseJSON(r.t, r.command, r.out) }

func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

func contains(t *testing.T, name, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(flat(text), flat(want)) {
			t.Errorf("%s: missing %q in:\n%s", name, want, text)
		}
	}
}

func lacks(t *testing.T, name, text string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(flat(text), flat(s)) {
			t.Errorf("%s: unexpected %q in:\n%s", name, s, text)
		}
	}
}

// fileHas requires each of wants in a file of the home.
func (h *home) fileHas(rel string, wants ...string) {
	h.t.Helper()
	contains(h.t, rel, h.read(rel), wants...)
}

func (h *home) fileLacks(rel string, unwanted ...string) {
	h.t.Helper()
	if h.exists(rel) {
		lacks(h.t, rel, h.read(rel), unwanted...)
	}
}

func (h *home) fileIs(rel, want string) {
	h.t.Helper()
	if got := h.read(rel); got != want {
		h.t.Errorf("%s is\n%s\nwant\n%s", rel, got, want)
	}
}

func (h *home) links(rel, target string) {
	h.t.Helper()
	if got, err := os.Readlink(h.path(rel)); err != nil || got != h.path(target) {
		h.t.Errorf("%s links to %q (%v), want %s", rel, got, err, target)
	}
}

func (h *home) missing(rels ...string) {
	h.t.Helper()
	for _, rel := range rels {
		if h.exists(rel) {
			h.t.Errorf("%s exists", rel)
		}
	}
}

// value is decoded JSON.
type value struct {
	t *testing.T
	v any
}

func parseJSON(t *testing.T, name, text string) value {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", name, err, text)
	}
	return value{t, v}
}

func (h *home) json(rel string) value { h.t.Helper(); return parseJSON(h.t, rel, h.read(rel)) }

// at walks map keys, and list items by their "name" or by index.
func (v value) at(path ...any) value {
	v.t.Helper()
	for _, step := range path {
		switch node := v.v.(type) {
		case map[string]any:
			key, _ := step.(string)
			v.v = node[key]
		case []any:
			var found any
			for i, item := range node {
				entry, _ := item.(map[string]any)
				if step == i || entry["name"] != nil && entry["name"] == step {
					found = item
					break
				}
			}
			v.v = found
		default:
			v.v = nil
		}
	}
	return v
}

// is compares with want by its JSON form.
func (v value) is(want any) {
	v.t.Helper()
	if got, wanted := v.String(), (value{v.t, want}).String(); got != wanted {
		v.t.Errorf("got %s, want %s", got, wanted)
	}
}

func (v value) String() string {
	data, _ := json.Marshal(v.v)
	return string(data)
}

func (v value) len() int {
	switch node := v.v.(type) {
	case map[string]any:
		return len(node)
	case []any:
		return len(node)
	}
	return 0
}

// tree maps every path under root to its content, or "-> target" for a link.
// It leaves out Git's files and tackroom's cache of source checkouts.
func (h *home) tree(root string) map[string]string {
	h.t.Helper()
	files := map[string]string{}
	h.must(filepath.WalkDir(h.path(root), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(h.dir, path)
		rel = filepath.ToSlash(rel)
		switch {
		case d.IsDir() && (rel == "bin" || rel == "tmp" || rel == ".agents/external" || d.Name() == ".git"):
			return filepath.SkipDir
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			files[rel] = "-> " + target
			return err
		case d.Type().IsRegular() && rel != ".scheduler-calls":
			data, err := os.ReadFile(path)
			files[rel] = string(data)
			return err
		}
		return nil
	}))
	return files
}

// unchanged runs do and requires every file under root to stay as it was.
func (h *home) unchanged(root string, do func()) {
	h.t.Helper()
	before := h.tree(root)
	do()
	after := h.tree(root)
	for path, content := range before {
		if now, ok := after[path]; !ok || now != content {
			h.t.Errorf("%s changed from\n%s\nto\n%s", path, content, now)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			h.t.Errorf("%s was created", path)
		}
	}
}

// installed runs a harness that is on the caller's PATH from inside the home,
// or skips the check. TACKROOM_E2E_REQUIRE names the ones that must be there.
func (h *home) installed(name string) {
	h.t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		if slices.Contains(strings.Split(os.Getenv("TACKROOM_E2E_REQUIRE"), ","), name) {
			h.t.Fatalf("%s is required and not installed", name)
		}
		h.t.Skipf("%s is not installed", name)
	}
	path, err = filepath.Abs(path)
	h.must(err)
	h.remove("bin/" + name)
	h.script("bin/"+name, fmt.Sprintf("#!/bin/sh\nPATH=\"$PATH:%s\" exec '%s' \"$@\"\n", realPath, path))
}

const root = ".agents/tackroom.yaml"

// agentEntry is the tackroom.yaml entry setup writes for a harness key.
func agentEntry(key string, extra ...string) string {
	p := harnessFor(key)
	entry := "  - name: " + key + "\n    enabled: true\n    skill_root: ~/" + p.skills + "\n"
	if p.roles != "" {
		entry += "    agent_root: ~/" + p.roles + "\n"
	}
	entry += "    detect: " + p.exe + "\n"
	for _, line := range extra {
		entry += "    " + line + "\n"
	}
	return entry
}

// configure writes a config root with one shared skill for the given
// harnesses, then the rest of tackroom.yaml.
func (h *home) configure(harnesses string, rest string) {
	h.t.Helper()
	config := "version: 1\nagents:\n"
	for _, key := range strings.Split(harnesses, ",") {
		config += agentEntry(key)
	}
	h.write(root, config+rest)
	h.skill(".agents/skills/sample", "")
}

func (h *home) skill(rel, body string) {
	h.t.Helper()
	name := filepath.Base(rel)
	h.write(rel+"/SKILL.md", "---\nname: "+name+"\ndescription: The "+name+" skill.\n---\n\n"+body+"\n")
}

func skipOn(t *testing.T, goos, why string) {
	t.Helper()
	if runtime.GOOS == goos {
		t.Skip(why)
	}
}

func renamed(h *home, from, to string) error { return os.Rename(h.path(from), h.path(to)) }
