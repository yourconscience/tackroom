package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// harness is what docs/harnesses.md and docs/roles.md promise for one key.
type harness struct {
	key, exe      string
	skills, roles string // folders under the home; no roles folder means no roles
	// ownSkills says how skills reach it when the config root is ~/.agents:
	// "link" into its skill folder, "native" when it reads ~/.agents/skills
	// itself, "settings" when setup adds the folder to its settings.
	ownSkills string
	entry     []string // extra lines of its agent entry
	// yours is what the user already had there. All of it must survive.
	yours map[string]string
}

const (
	yourServer = `{"keep": "me", "mcpServers": {"mine": {"type": "stdio", "command": "mine-mcp", "args": ["--mine"]}}}`
	yourHooks  = `"hooks": {"Stop": [{"matcher": "", "hooks": [{"type": "command", "command": "echo mine", "timeout": 1}]}]}`
)

var harnesses = []harness{
	{key: "claude", exe: "claude", skills: ".claude/skills", roles: ".claude/agents", ownSkills: "link",
		entry: []string{"settings: {model: opus, statusLine.type: command}"},
		yours: map[string]string{".claude.json": yourServer, ".claude/settings.json": `{"theme": "dark", ` + yourHooks + `}`}},
	{key: "codex", exe: "codex", skills: ".codex/skills", roles: ".codex/agents", ownSkills: "link",
		entry: []string{"settings: {model: gpt-5.6, tui.notifications: true}"},
		yours: map[string]string{
			".codex/config.toml": "# my notes\napproval_policy = \"never\" # stays\n\n[mcp_servers.mine]\ncommand = \"mine-mcp\"\nargs = [\"--mine\"]\n\n[features] # flags\nunified_exec = true\n\n[features.custom]\nhooks = false\n\n[profiles.default]\nmodel = \"gpt-5\"\n",
			".codex/hooks.json":  `{` + yourHooks + `}`}},
	{key: "droid", exe: "droid", skills: ".factory/skills", roles: ".factory/droids", ownSkills: "link",
		yours: map[string]string{".factory/mcp.json": yourServer, ".factory/settings.json": `{"model": "keep"}`}},
	{key: "omp", exe: "omp", skills: ".omp/agent/skills", roles: ".omp/agent/agents", ownSkills: "link",
		entry: []string{"settings: {theme.dark: tackroom}"},
		yours: map[string]string{".omp/agent/mcp.json": yourServer, ".omp/agent/config.yml": "# my notes\nkeep: me\n", ".omp/agent/hooks/post/mine.ts": "// mine\n"}},
	{key: "opencode", exe: "opencode", skills: ".config/opencode/skills", roles: ".config/opencode/agents", ownSkills: "native",
		yours: map[string]string{".config/opencode/opencode.json": `{"$schema": "https://opencode.ai/config.json", "theme": "keep", "mcp": {
			"mine": {"type": "local", "command": ["mine-mcp", "--mine"], "enabled": true},
			"far": {"type": "remote", "url": "https://example.test/mcp", "enabled": true}}}`}},
	{key: "pi", exe: "pi", skills: ".pi/agent/skills", roles: ".pi/agent/agents", ownSkills: "link",
		entry: []string{"settings: {defaultModel: gpt-5.6}"},
		yours: map[string]string{".pi/agent/mcp.json": yourServer, ".pi/agent/settings.json": `{"defaultProvider": "keep", "packages": ["npm:mine@1.0.0"]}`}},
	{key: "qwen-code", exe: "qwen", skills: ".qwen/skills", roles: ".qwen/agents", ownSkills: "settings",
		yours: map[string]string{".qwen/settings.json": `{"ui": {"theme": "keep"}, "skills": {"disabled": ["old"], "directories": ["/my/skills"]}, "mcpServers": {"mine": {"command": "mine-mcp"}}, ` + yourHooks + `}`}},
	{key: "cursor", exe: "cursor-agent", skills: ".cursor/skills", roles: ".cursor/agents", ownSkills: "native",
		yours: map[string]string{".cursor/mcp.json": yourServer, ".cursor/hooks.json": `{"version": 1, "hooks": {"afterFileEdit": [{"command": "mine-format"}]}}`}},
	{key: "devin", exe: "devin", skills: ".config/devin/skills", ownSkills: "native",
		yours: map[string]string{".config/devin/mcp_config.json": yourServer}},
	{key: "gemini", exe: "gemini", skills: ".gemini/skills", roles: ".gemini/agents", ownSkills: "native",
		yours: map[string]string{".gemini/settings.json": `{"ui": {"theme": "keep"}, "mcpServers": {"mine": {"command": "mine-mcp"}}}`}},
	{key: "copilot", exe: "copilot", skills: ".copilot/skills", roles: ".copilot/agents", ownSkills: "native",
		yours: map[string]string{".copilot/mcp-config.json": yourServer, ".copilot/hooks/mine.json": `{"version": 1, "hooks": {"Stop": [{"type": "command", "command": "echo mine"}]}}`}},
	{key: "grok", exe: "grok", skills: ".grok/skills", roles: ".grok/agents", ownSkills: "native",
		yours: map[string]string{".grok/config.toml": "model = \"grok-4.6\" # stays\n\n[mcp_servers.mine]\ncommand = \"mine-mcp\"\n"}},
	{key: "dsh", exe: "dsh", skills: ".dsh/skills", ownSkills: "native",
		yours: map[string]string{".dsh/cordis.patch.yml": "# my notes\n- remove: something\n"}},
	{key: "agy", exe: "agy", skills: ".gemini/config/skills", roles: ".gemini/config/agents", ownSkills: "link",
		entry: []string{"settings: {theme: dark}"},
		yours: map[string]string{".gemini/config/mcp_config.json": yourServer, ".gemini/config/hooks.json": `{"mine": {"enabled": true, "Stop": [{"type": "command", "command": "echo mine"}]}}`, ".gemini/antigravity-cli/settings.json": `{"keep": "me"}`}},
	{key: "kimi", exe: "kimi", skills: ".kimi-code/skills", roles: ".kimi-code/agents", ownSkills: "native",
		yours: map[string]string{".kimi-code/mcp.json": yourServer, ".kimi-code/config.toml": "# my notes\nkeep = \"me\"\n\n[[hooks]]\nevent = \"Stop\"\ncommand = \"echo mine\"\n"}},
	{key: "amp", exe: "amp", skills: ".agents/skills", ownSkills: "settings",
		yours: map[string]string{".config/amp/settings.jsonc": "{\n  // Amp accepts comments.\n  \"amp.url\": \"http://localhost:8317\",\n  \"amp.skills.path\": \"~/team-skills\",\n  \"amp.mcpServers\": {\"mine\": {\"command\": \"mine-mcp\", \"args\": [],},},\n}\n"}},
}

func harnessFor(key string) harness {
	for _, h := range harnesses {
		if h.key == key {
			return h
		}
	}
	panic("no harness " + key)
}

func keys() []string {
	var out []string
	for _, h := range harnesses {
		out = append(out, h.key)
	}
	return out
}

func executables() []string {
	var out []string
	for _, h := range harnesses {
		out = append(out, h.exe)
	}
	return out
}

// everything declares each surface, with a value per harness where the format
// allows one.
const everything = `mcp_servers:
  - name: local
    enabled: true
    command: local-mcp
    args: ["--port", "9999"]
    env: {API_TOKEN: "${API_TOKEN}", MODE: fast}
  - name: docs
    enabled: true
    url: https://mcp.example.com/mcp
    headers: {Authorization: "Bearer ${DOCS_TOKEN}", X-Region: eu}
  - name: off
    enabled: false
    command: off-mcp
hooks:
  - {name: on-stop, enabled: true, event: Stop, command: ~/.agents/hooks/run.sh stop, timeout: 15}
  - {name: on-start, enabled: true, event: SessionStart, command: ~/.agents/hooks/run.sh start}
  - {name: on-end, enabled: true, event: SessionEnd, command: ~/.agents/hooks/run.sh end, timeout: 30}
  - {name: on-tool, enabled: true, event: PreToolUse, command: ~/.agents/hooks/run.sh tool}
  - {name: on-note, enabled: true, event: Notification, command: ~/.agents/hooks/run.sh note, agents: [%s]}
`

var sharedRoles = map[string]string{
	"reviewer": `---
name: reviewer
description: "Review: safely"
model: opus
effort: high
tools: [Read, WebSearch, Write, Bash, read]
color: purple
claude: {model: claude-custom}
codex: {model: gpt-custom, model_reasoning_effort: max}
opencode: {model: anthropic/custom, temperature: 0.1, mode: primary}
omp: {model: gpt-omp, thinking-level: max}
qwen: {approval_mode: plan}
cursor: {model: composer-2, readonly: true}
copilot: {model: copilot-custom}
grok: {model: grok-custom}
gemini: {model: gemini-custom}
---

Review carefully.
`,
	// Nothing per harness: each one's own mapping of a model tier shows.
	"builder": "---\nname: builder\ndescription: Builds features\nmodel: opus\neffort: turbo\ntools: Read, Grep\n---\n\nBuild it.\n",
	"judge":   "---\nname: judge\ndescription: Judges the text\ntools: []\n---\n\nJudge it.\n",
}

func (h *home) everySurface(target harness) {
	h.t.Helper()
	h.write(root, "version: 1\nagents:\n"+agentEntry(target.key, target.entry...)+fmt.Sprintf(everything, target.key))
	h.write(".agents/AGENTS.md", "# Shared instructions\n")
	h.script(".agents/hooks/run.sh", "#!/bin/sh\n")
	h.skill(".agents/skills/sample", "Do it.")
	for name, role := range sharedRoles {
		h.write(".agents/agents/"+name+".md", role)
	}
}

// Setup then sync, for every harness with every surface declared and the
// user's own content already in its files. testdata holds what the home looks
// like afterwards and what status says about it.
func TestSetupInstallsEverySurface(t *testing.T) {
	for _, target := range harnesses {
		t.Run(target.key, func(t *testing.T) {
			t.Parallel()
			h := newHome(t, target.exe)
			for path, content := range target.yours {
				h.write(path, content)
			}
			h.everySurface(target)
			h.ok("setup", "--agents", target.key, "--no-cron").has("Everything is synced.")
			h.golden("harness/" + target.key)

			h.unchanged(".", func() {
				h.ok("sync").has("changes none")
				h.ok("setup", "--agents", target.key, "--no-cron").has("Already set up; everything is synced.")
			})
			h.ok("status", "--exit-code")
			h.ok("doctor")

			mirror := target.skills + "/sample"
			switch target.ownSkills {
			case "link":
				h.links(mirror, ".agents/skills/sample")
			case "native":
				h.missing(target.skills)
			}
		})
	}
}

// With the config root elsewhere, a harness that reads ~/.agents/skills itself
// needs links too, and nothing is forced onto ~/.agents.
func TestConfigRootElsewhere(t *testing.T) {
	t.Parallel()
	h := newHome(t, executables()...)
	h.env = []string{"TACKROOM_HOME=" + h.path("dotfiles/agents")}
	h.mkdir("dotfiles/agents")
	h.write("dotfiles/agents/AGENTS.md", "# Shared\n")
	h.skill("dotfiles/agents/skills/sample", "")
	h.ok("setup", "--agents", strings.Join(keys(), ","), "--no-cron")
	for _, target := range harnesses {
		if target.ownSkills != "settings" {
			h.links(target.skills+"/sample", "dotfiles/agents/skills/sample")
		}
	}
	h.links(".claude/CLAUDE.md", "dotfiles/agents/AGENTS.md")
	h.json(".config/amp/settings.json").at("amp.skills.path").is(h.path("dotfiles/agents/skills"))
	contains(t, "qwen skills", h.json(".qwen/settings.json").at("skills", "directories").String(), "dotfiles/agents/skills")
	h.missing(".agents")
	h.ok("status", "--exit-code")
}

// A folder variable of a harness moves the files it reads there.
func TestFolderVariables(t *testing.T) {
	for _, c := range []struct{ key, variable, usual, files string }{
		{"copilot", "COPILOT_HOME", ".copilot", "mcp-config.json hooks/tackroom.json copilot-instructions.md"},
		{"grok", "GROK_HOME", ".grok", "config.toml hooks/tackroom.json AGENTS.md"},
		{"dsh", "DSH_HOME", ".dsh", "cordis.patch.yml AGENTS.md"},
		{"kimi", "KIMI_CODE_HOME", ".kimi-code", "mcp.json config.toml agents/reviewer.md"},
		{"opencode", "XDG_CONFIG_HOME", ".config", "opencode/opencode.json"},
	} {
		t.Run(c.key, func(t *testing.T) {
			t.Parallel()
			target := harnessFor(c.key)
			h := newHome(t, target.exe)
			h.env = []string{c.variable + "=" + h.path("moved")}
			h.everySurface(target)
			h.ok("sync")
			for _, file := range strings.Fields(c.files) {
				if !h.exists("moved/" + file) {
					t.Errorf("$%s/%s was not written", c.variable, file)
				}
				h.missing(c.usual + "/" + file)
			}
			h.ok("status", "--exit-code")
		})
	}
}

// Two accounts of one harness: config_dir moves every surface of its entry.
func TestSecondAccount(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.everySurface(harnessFor("claude"))
	h.replace(root, "mcp_servers:", "  - {name: claude-work, enabled: true, harness: claude, config_dir: ~/.claude-work, detect: claude}\nmcp_servers:")
	h.ok("sync")
	h.links(".claude-work/skills/sample", ".agents/skills/sample")
	h.links(".claude-work/CLAUDE.md", ".agents/AGENTS.md")
	h.fileHas(".claude-work/agents/reviewer.md", "Generated by tackroom")
	h.fileHas(".claude-work/.claude.json", "local-mcp")
	h.fileHas(".claude-work/settings.json", "run.sh stop")
	h.fileLacks(".claude-work/settings.json", "run.sh note") // that hook names claude alone
	h.replace(root, "claude-work, enabled: true, harness: claude, config_dir: ~/.claude-work", "claude-work, enabled: true, harness: claude, config_dir: ~/.claude")
	h.fail(args("sync"), "claude-work")
}

// golden compares the home without its config root and state, and what status
// says about it, with a file in testdata.
func (h *home) golden(name string) {
	h.t.Helper()
	files := h.tree(".")
	var paths []string
	for path := range files {
		if !strings.HasPrefix(path, ".agents/") && !strings.HasPrefix(path, ".local/") {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	var b strings.Builder
	for _, path := range paths {
		content := strings.TrimSuffix(files[path], "\n")
		if strings.HasSuffix(path, ".ts") && strings.Contains(content, "Generated by tackroom") {
			// The module's fixed body is embedded source; its values are not.
			content = strings.Join(slices.DeleteFunc(strings.Split(content, "\n"), func(line string) bool { return !strings.HasPrefix(line, "const ") }), "\n")
		}
		fmt.Fprintf(&b, "=== ~/%s\n%s\n\n", path, content)
	}
	fmt.Fprintf(&b, "=== tackroom status --json\n%s", h.ok("status", "--json").out)
	got := strings.ReplaceAll(b.String(), h.dir, "$HOME")

	file := filepath.Join("testdata", filepath.FromSlash(name)+".golden")
	if *update {
		h.must(os.MkdirAll(filepath.Dir(file), 0o755))
		h.must(os.WriteFile(file, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(file)
	h.must(err)
	if got != string(want) {
		h.t.Errorf("%s differs; run go test ./e2e -update if the change is intended:\n%s", file, firstDifference(string(want), got))
	}
}

// firstDifference shows the first lines that differ, under their file's name.
func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	section := ""
	for i := 0; i < max(len(w), len(g)); i++ {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return fmt.Sprintf("%s\nline %d\n- %s\n+ %s", section, i+1, a, b)
		}
		if strings.HasPrefix(a, "=== ") {
			section = a
		}
	}
	return ""
}
