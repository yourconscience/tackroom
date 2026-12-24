package e2e

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var question = regexp.MustCompile(`\[(Y/n|y/N)\]`)

// terminal runs tackroom on a pseudo-terminal cols wide. It types keys once the
// screen shows ready, and answers no to every y/N question after that.
func (h *home) terminal(cols int, ready, keys string, args ...string) string {
	h.t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	h.must(err)
	defer master.Close()
	ioctl := func(request uintptr, arg unsafe.Pointer) {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), request, uintptr(arg)); errno != 0 {
			h.t.Fatalf("ioctl %#x: %v", request, errno)
		}
	}
	var unlock, number int32
	ioctl(syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	ioctl(syscall.TIOCGPTN, unsafe.Pointer(&number))
	size := [4]uint16{40, uint16(cols)}
	ioctl(syscall.TIOCSWINSZ, unsafe.Pointer(&size))
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	h.must(err)

	cmd := h.command(append([]string{"tackroom"}, args...)...)
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	h.must(cmd.Start())
	slave.Close()
	timer := time.AfterFunc(10*time.Second, func() { h.t.Errorf("tackroom %s waits for input", strings.Join(args, " ")); _ = cmd.Process.Kill() })
	defer timer.Stop()

	var screen strings.Builder
	typed, answered := false, 0
	buf := make([]byte, 4096)
	for {
		n, err := master.Read(buf)
		screen.Write(buf[:n])
		if err != nil { // EIO once the program is gone
			break
		}
		if !typed && keys != "" && strings.Contains(screen.String(), ready) {
			typed = true
			_, err = io.WriteString(master, keys)
			h.must(err)
		}
		for ; answered < len(question.FindAllString(screen.String(), -1)); answered++ {
			_, err = io.WriteString(master, "n\r")
			h.must(err)
		}
	}
	_ = cmd.Wait()
	return screen.String()
}

// The review screen of setup --review, driven by its keys.
func TestReviewScreen(t *testing.T) {
	const down, right = "\x1b[B", "\x1b[C"
	seeded := func(t *testing.T) *home {
		h := newHome(t, "claude", "codex")
		h.skill(".claude/skills/differs", "Claude's copy.")
		h.skill(".codex/skills/differs", "Codex's copy.")
		h.skill(".claude/skills/only", "")
		h.skill(".claude/skills/same", "")
		h.skill(".codex/skills/same", "")
		return h
	}
	review := []string{"setup", "--review", "--no-cron", "--agents", "claude,codex"}
	for name, c := range map[string]struct {
		keys   string
		shared string
		text   string
	}{
		"defaults":                 {"\ry", "differs only same", "Claude's copy."},
		"other copy":               {right + "\ry", "differs only same", "Codex's copy."},
		"other copy and back":      {right + right + "\r\r", "differs only same", "Claude's copy."},
		"keep one":                 {" \ry", "only same", ""},
		"cycle back to share":      {"   \ry", "differs only same", "Claude's copy."},
		"skip all":                 {"s\ry", "same", ""},
		"skip all, then share all": {"sa\ry", "differs only same", "Claude's copy."},
		"past the last row":        {down + down + down + " \ry", "differs same", "Claude's copy."},
		"past the first row":       {"kk \ry", "only same", ""},
		"back out of the question": {"\rn \ry", "only same", ""},
		"abort":                    {"q", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := seeded(t)
			h.terminal(100, "differs", c.keys, review...)
			var shared []string
			for _, skill := range []string{"differs", "only", "same"} {
				if h.exists(".agents/skills/" + skill) {
					shared = append(shared, skill)
				}
			}
			if got := strings.Join(shared, " "); got != c.shared {
				t.Errorf("shared %q, want %q", got, c.shared)
			}
			if c.text != "" {
				h.fileHas(".agents/skills/differs/SKILL.md", c.text)
			}
		})
	}
}

// On a terminal, sources add lists the skills and asks which.
func TestSkillPicker(t *testing.T) {
	t.Parallel()
	for keys, want := range map[string]string{"1, tdd\r": "grill tdd", "all\r": "grill notes tdd", "\r": "", "7\r": ""} {
		h := newHome(t, "claude")
		h.configure("claude", "")
		url, _, _ := h.upstream("up")
		h.terminal(100, "Add which?", keys, "skill", "sources", "add", url)
		var added []string
		for _, name := range []string{"grill", "notes", "tdd"} {
			if h.exists(".claude/skills/" + name) {
				added = append(added, name)
			}
		}
		if got := strings.Join(added, " "); got != want {
			t.Errorf("typing %q added %q, want %q", keys, got, want)
		}
	}
}

// Color and width follow the terminal. A pipe gets neither.
func TestTerminalOutput(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex", "droid", "pi")
	h.configure("claude,codex,droid,pi", "hooks:\n  - {name: pre-tool-use-guard, enabled: true, event: PreToolUse, command: x, agents: [pi, claude]}\n")
	names := []string{"sample"}
	for i := range 20 {
		names = append(names, fmt.Sprintf("skill-%02d-%s", i, []string{"a", "lint", "code-review", "x", "release-notes-draft"}[i%5]))
		h.skill(".agents/skills/"+names[i+1], "")
	}
	h.ok("sync").hasNot("\x1b")
	for _, cols := range []int{60, 80, 120} {
		out := h.terminal(cols, "", "", "status", "--verbose")
		if !strings.Contains(out, "\x1b[3") {
			t.Errorf("no color on a terminal:\n%s", out)
		}
		plain := escapes.ReplaceAllString(out, "")
		for _, line := range strings.Split(strings.ReplaceAll(plain, "\r", ""), "\n") {
			if width := len([]rune(line)); width > cols && !strings.Contains(line, "/") && !strings.HasPrefix(line, "warning:") {
				t.Errorf("%d columns: line of %d: %q", cols, width, line)
			}
			if strings.HasSuffix(line, "-") {
				t.Errorf("%d columns: a name is split: %q", cols, line)
			}
		}
		contains(t, "status", plain, names...)
	}
	h.env = []string{"NO_COLOR=yes"}
	if out := h.terminal(80, "", "", "status"); strings.Contains(out, "\x1b[3") {
		t.Errorf("NO_COLOR=yes still printed color:\n%q", out)
	}
	h.env = []string{"CLICOLOR_FORCE=1"}
	h.ok("status").has("\x1b[3")
}
