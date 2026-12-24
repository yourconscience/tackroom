package e2e

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestCommandLine(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	for _, form := range []string{"version", "--version"} {
		if got := h.ok(form).out; got != "tackroom 1.2.3-e2e\n" {
			t.Errorf("%s printed %q", form, got)
		}
	}
	for _, group := range []string{"mcp", "skill", "hook", "config"} {
		h.ok(group, "--help").has("tackroom " + group + " ")
	}
	h.ok("sync", "--help")
	for line, want := range map[string]string{
		"setup x": "setup does not accept positional arguments", "status x": "status does not accept positional arguments",
		"sync x": "sync does not accept positional arguments", "sync pull": "sync does not accept positional arguments",
		"doctor x": "doctor does not accept positional arguments", "view x": "positional",
		"skill x": `unknown skill subcommand "x"`, "mcp x": `unknown mcp subcommand "x"`, "skill info": "skill info requires a skill name",
		// Removed in earlier releases; they must not come back as something else.
		"inspect": `unknown subcommand "inspect"`, "audit": `unknown subcommand "audit"`, "external list": `unknown subcommand "external"`,
		"render": `unknown subcommand "render"`, "promote x": `unknown subcommand "promote"`, "skill external list": `unknown skill subcommand "external"`,
	} {
		h.fail(args(line), want)
	}
	// cron logs what pull prints, on every run.
	if got := h.fail(args("pull x"), "pull does not accept positional arguments").err; strings.Count(got, "\n") != 1 {
		t.Errorf("pull printed more than its error:\n%s", got)
	}
	h.fail(args("sync"), "tackroom.yaml")
	if r := h.run("status", "--exit-code"); r.code != 2 {
		t.Errorf("status --exit-code without a config: exit %d, want 2", r.code)
	}
	h.missing(".agents")
}

// --config, then $TACKROOM_HOME, then ~/.agents. Never the current folder.
func TestConfigRoot(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	for _, dir := range []string{".agents", "tackroom-home", "explicit", "cwd"} {
		h.write(dir+"/tackroom.yaml", "version: 1\nagents:\n"+agentEntry("claude"))
	}
	h.cwd = h.path("cwd")
	h.ok("config", "validate").has(h.path(".agents/tackroom.yaml"))
	h.env = []string{"TACKROOM_HOME=" + h.path("tackroom-home")}
	h.ok("config", "validate").has(h.path("tackroom-home/tackroom.yaml"))
	h.ok("config", "validate", "--config", h.path("explicit/tackroom.yaml")).has(h.path("explicit/tackroom.yaml"))
	h.env = nil
	h.remove(".agents")
	h.fail(args("config validate")).hasNot(h.path("cwd"))

	// A root in a linked worktree would leave dangling links behind.
	h.write("linked/tackroom.yaml", "version: 1\nagents:\n"+agentEntry("claude"))
	h.write("linked/.git", "gitdir: elsewhere\n")
	h.write("repo/.worktrees/x/tackroom.yaml", "version: 1\nagents:\n"+agentEntry("claude"))
	h.symlink(h.path("repo/.worktrees/x"), "alias")
	for _, dir := range []string{"linked", "repo/.worktrees/x", "alias"} {
		h.fail([]string{"sync", "--config", h.path(dir + "/tackroom.yaml")}, "canonical checkout")
	}
	h.missing(".claude")

	// ~/.agents may itself be a link to the config root.
	h.symlink(h.path("explicit"), ".agents")
	h.skill("explicit/skills/sample", "")
	h.ok("sync")
	h.ok("status", "--exit-code")

	// The file names of the tool's former name stop it.
	h.write("explicit/dotagents.local.yaml", "version: 1\n")
	h.fail(args("sync"), "mv dotagents.local.yaml tackroom.local.yaml")
	h.write("explicit/tackroom.local.yaml", "agents: []\n")
	h.ok("sync")
	h.write("legacy/dotagents.yaml", "version: 1\n")
	h.fail([]string{"setup", "--no-cron", "--config", h.path("legacy/tackroom.yaml")}, "mv dotagents.yaml tackroom.yaml")
	h.missing("legacy/tackroom.yaml")
}

func TestLocalOverlay(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex")
	h.configure("claude,codex", "mcp_servers:\n  - {name: shared, enabled: true, command: shared-mcp}\n  - {name: other, enabled: true, command: other-mcp}\n")
	h.write(".agents/tackroom.local.yaml", "agents:\n  - {name: codex, enabled: false, skill_root: ~/.codex/skills}\nmcp_servers:\n  - {name: shared, enabled: true, command: local-mcp}\n  - {name: extra, enabled: true, command: extra-mcp}\n")
	h.ok("sync")
	servers := h.json(".claude.json").at("mcpServers")
	servers.at("shared", "command").is("local-mcp")
	servers.at("other", "command").is("other-mcp")
	servers.at("extra", "command").is("extra-mcp")
	h.missing(".codex")
	h.write(".agents/tackroom.local.yaml", "agents: {broken")
	h.unchanged(".", func() { h.fail(args("sync"), "tackroom.local.yaml") })
}

// A config that is wrong is refused by name before anything is written.
func TestInvalidConfig(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex", "dsh")
	for rest, want := range map[string]string{
		"nonsense: [": "line",
		"agents: []":  "agents",
		"mcp_servers:\n  - {name: a, enabled: true}":                                                     "a",
		"mcp_servers:\n  - {name: a, command: x, url: 'https://x'}":                                      "a",
		"mcp_servers:\n  - {name: a, url: 'ftp://x'}":                                                    "a",
		"mcp_servers:\n  - {name: a, url: 'https://x', env: {K: v}}":                                     "a",
		"mcp_servers:\n  - {name: a, command: x, headers: {K: v}}":                                       "a",
		"mcp_servers:\n  - {name: a, enabled: true, url: 'https://x', headers: {X-Key: 'token ${KEY}'}}": "leave codex out",
		"hooks:\n  - {name: slow, enabled: true, event: Stop, command: x, timeout: -1}":                  "negative timeout",
	} {
		h.configure("claude,codex", rest+"\n")
		h.fail(args("config validate"), want)
		h.fail(args("sync"), want)
		h.missing(".claude", ".codex")
	}
	h.configure("claude,codex", "mcp_servers:\n  - {name: a, enabled: true, agents: [claude], url: 'https://x', headers: {X-Key: 'token ${KEY}'}}\n")
	h.ok("sync")
	h.configure("dsh", "mcp_servers:\n  - {name: bad name, enabled: true, command: x}\n")
	h.fail(args("sync"), "bad name")
	h.configure("dsh", "mcp_servers:\n  - {name: one, enabled: true, command: x}\n  - {name: two, enabled: true, command: x}\n")
	h.ok("sync")
	if rows := strings.Count(h.read(".dsh/cordis.patch.yml"), "- insert:"); rows != 1 {
		t.Errorf("%d insert operations, want one that holds every server", rows)
	}
}

// Claude Code's key was claude-code once, and Qwen Code answers to qwen.
func TestFormerHarnessKeys(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "qwen")
	h.configure("claude,qwen-code", "mcp_servers:\n  - {name: local, enabled: true, command: local-mcp, agents: [claude-code, qwen]}\n")
	h.replace(root, "name: claude\n", "name: claude-code\n")
	h.ok("setup", "--no-cron", "--agents", "claude-code,qwen")
	h.links(".claude/skills/sample", ".agents/skills/sample")
	h.fileHas(".claude.json", "local-mcp")
	h.fileHas(".qwen/settings.json", "local-mcp")
	h.write(root, "version: 1\nagents:\n"+agentEntry("claude")+strings.Replace(agentEntry("claude"), "name: claude", "name: claude-code", 1))
	h.fail(args("sync"), "duplicated")
}

// config set changes one line and keeps comments, unknown keys and quoting.
func TestConfigSet(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex")
	h.configure("claude,codex", "# my comment\nfuture_key: keep\nmcp_servers:\n  - name: tracker\n    enabled: true\n    command: echo\n    args: [x]\n    agents:\n      - claude\n")
	before := h.read(root)
	h.ok("config", "set", "mcp_servers/tracker/enabled", "false")
	h.fileIs(root, strings.Replace(before, "enabled: true\n    command: echo", "enabled: false\n    command: echo", 1))
	h.ok("config", "set", "mcp_servers/tracker/agents", `["claude","codex"]`)
	h.ok("config", "set", "mcp_servers/tracker/args", `["true"]`)
	h.fileHas(root, "- claude\n      - codex\n", `"true"`, "# my comment", "future_key: keep")
	h.unchanged(".agents", func() {
		h.fail(args("config set mcp_servers/tracker/enabledd true"))
		h.fail(args("config set mcp_servers/nope/enabled true"))
	})
	// Adding a server again replaces it whole.
	h.ok("mcp", "add", "tracker", "--command", "new-command")
	h.fileHas(root, "command: new-command", "# my comment")
	h.fileLacks(root, `"true"`)
	h.ok("config", "print").has("skill_root: " + h.path(".claude/skills"))
	h.fileHas(root, "skill_root: ~/.claude/skills")
}

// The config root's README lists its skills between two markers.
func TestReadmeInventory(t *testing.T) {
	t.Parallel()
	const begin, end = "<!-- BEGIN GENERATED SKILLS -->\n", "<!-- END GENERATED SKILLS -->\n"
	h := newHome(t, "claude")
	h.configure("claude", "")
	h.write(".agents/agents/reviewer.md", sharedRoles["reviewer"])
	h.write(".agents/README.md", "# By hand\n")
	h.ok("sync")
	h.ok("doctor")
	h.fileIs(".agents/README.md", "# By hand\n")
	h.skill(".agents/skills/alpha", "")
	h.skill(".agents/skills/.hidden", "")
	h.write(".agents/skills/not-a-skill/README.txt", "x\n")
	h.write(".agents/README.md", "# Before\n\n"+begin+"stale\n"+end+"\n# After\n")
	h.fail(args("doctor"), "generated block is stale; run: tackroom sync")
	want := "# Before\n\n" + begin + "2 skills ship with this repo:\n\n`alpha` `sample`\n" + end + "\n# After\n"
	h.ok("sync")
	h.fileIs(".agents/README.md", want)
	h.ok("sync")
	h.fileIs(".agents/README.md", want)
	h.ok("doctor").has("exact inventory of 2 skills")
	for _, broken := range []string{"# X\n" + begin, "# X\n" + begin + begin + end} {
		h.write(".agents/README.md", broken)
		h.fail(args("sync"), "README skills markers must each appear exactly once")
		h.fileIs(".agents/README.md", broken)
	}
	h.write(".agents/README.md", "# X\n"+begin+end)
	h.remove(".agents/skills")
	h.run("sync")
	h.fileHas(".agents/README.md", "0 skills ship with this repo:")
}

// Up to 2.8 releases shipped memory scripts and recorded them in a manifest. A
// sync removes the ones nobody changed and nothing else, whatever it lists.
func TestRetiredStarterFiles(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	h.write(".agents/memory/hooks/old.sh", "old hook\n")
	h.write(".agents/memory/hooks/edited.sh", "edited\n")
	h.write(".agents/memory/hooks/mine.sh", "old hook\n")
	h.write("outside.txt", "old hook\n")
	h.write(".agents/AGENTS.md", "old hook\n")
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("old hook\n")))
	var files []string
	for _, path := range []string{"memory/hooks/old.sh", "memory/hooks/edited.sh", "../outside.txt", "memory/lib/../../../outside.txt", h.path("outside.txt"), "AGENTS.md"} {
		files = append(files, fmt.Sprintf("%q: %q", path, hash))
	}
	h.write(".agents/.tackroom-starter.json", `{"version": 1, "files": {`+strings.Join(files, ", ")+`}}`)
	h.unchanged(".agents/memory", func() {
		h.ok("sync", "--dry-run").has("memory/hooks/old.sh")
		h.exec("", "git", "-C", h.path(".agents"), "init", "-q")
		h.runInput("n\n", "setup", "--review", "--no-cron").has("remove retired starter file memory/hooks/old.sh?")
	})
	h.write(".agents/.tackroom-starter.json", `{"version": 1, "files": {`+strings.Join(files, ", ")+`}}`)
	h.ok("sync")
	h.missing(".agents/memory/hooks/old.sh")
	h.fileIs(".agents/memory/hooks/edited.sh", "edited\n")
	h.fileIs(".agents/memory/hooks/mine.sh", "old hook\n")
	h.fileIs("outside.txt", "old hook\n")
	h.fileIs(".agents/AGENTS.md", "old hook\n")
	h.unchanged(".", func() { h.ok("sync") })

	// A script a hook still runs is the user's from then on.
	h.write(".agents/memory/hooks/old.sh", "old hook\n")
	h.write(".agents/.tackroom-starter.json", `{"version": 1, "files": {`+strings.Join(files, ", ")+`}}`)
	h.configure("claude", "hooks:\n  - {name: old, enabled: true, event: Stop, command: ~/.agents/memory/hooks/old.sh}\n")
	h.ok("sync").has("is yours now")
	h.fileIs(".agents/memory/hooks/old.sh", "old hook\n")
}
