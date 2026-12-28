package e2e

import (
	"slices"
	"strings"
	"testing"
)

// A first setup on a machine with two harnesses already in use.
func TestFirstSetup(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex")
	h.skill(".claude/skills/shared", "Claude's copy.")
	h.skill(".codex/skills/shared", "Codex's copy.")
	h.skill(".claude/skills/same", "The same.")
	h.skill(".codex/skills/same", "The same.")
	h.skill("elsewhere/linked", "")
	h.symlink(h.path("elsewhere/linked"), ".claude/skills/linked") // not the user's own folder: left alone
	h.write(".codex/agents/planner.toml", "name = \"planner\"\ndescription = \"Plans work\"\nmodel = \"gpt-5\"\nmodel_reasoning_effort = \"high\"\ndeveloper_instructions = \"Plan carefully\"\n")
	h.write(".claude/agents/reviewer.md", "---\nname: reviewer\ndescription: Mine\npermissionMode: plan\n---\n\nMy reviewer.\n")
	h.write(".claude.json", `{"mcpServers": {"local": {"type": "stdio", "command": "node", "args": ["server.js", "--token", "${TOKEN}"], "env": {"SECRET": "sk-real", "REF": "${REF}"}},
		"web": {"type": "http", "url": "https://mcp.example.com", "headers": {"Authorization": "Bearer sk-real", "X-Api-Key": "sk-real", "X-Region": "eu", "X-Token": "${env:TOK}"}}}}`)
	h.write("dotfiles/CLAUDE.md", "# From my dotfiles\n")
	h.symlink(h.path("dotfiles/CLAUDE.md"), ".claude/CLAUDE.md")
	before := h.tree(".")

	h.unchanged(".", func() {
		h.ok("setup", "--dry-run", "--no-cron").has("shared", "planner")
		h.ok("setup", "--json", "--no-cron").json().at("harnesses").is([]string{"claude", "codex"})
	})
	h.ok("setup", "--no-cron").has("Found 2 coding agents: claude, codex", "Everything is synced.")

	// Copied in: the first harness's copy, secrets as references, the role converted.
	h.fileHas(".agents/skills/shared/SKILL.md", "Claude's copy.")
	h.fileHas(".agents/skills/same/SKILL.md", "The same.")
	h.missing(".agents/skills/linked")
	h.fileHas(".agents/agents/planner.md", "name: planner", "description: Plans work", "Plan carefully")
	h.fileIs(".agents/AGENTS.md", "# From my dotfiles\n")
	h.fileHas(root, "SECRET: ${SECRET}", "REF: ${REF}", "- ${TOKEN}", "Authorization: Bearer ${WEB_AUTHORIZATION}", "X-Api-Key: ${WEB_X_API_KEY}", "X-Region: eu", "X-Token: ${TOK}", "- claude")
	h.fileLacks(root, "sk-real", "[{")

	// Only the starter set besides, and no reviewer over the user's own one.
	var starter []string
	for path := range h.tree(".agents") {
		starter = append(starter, strings.TrimPrefix(path, ".agents/"))
	}
	slices.Sort(starter)
	if got, want := strings.Join(starter, " "), ".agnix.toml .gitignore AGENTS.md agents/architect.md agents/builder.md agents/general.md agents/planner.md agents/researcher.md agents/tester.md "+
		"plugin.json skills/same/SKILL.md skills/shared/SKILL.md skills/tackroom/SKILL.md tackroom.local.yaml tackroom.lock tackroom.yaml"; got != want {
		t.Errorf("config root holds\n%s\nwant\n%s", got, want)
	}
	if got := h.exec("", "git", "-C", h.path(".agents"), "log", "--format=%s"); strings.TrimSpace(got.out) != "initialize agent configuration" {
		t.Errorf("first commit: %q %s", got.out, got.err)
	}
	if got := h.exec("", "git", "-C", h.path(".agents"), "status", "--porcelain"); got.out != "" {
		t.Errorf("left out of the first commit:\n%s", got.out)
	}

	// Both harnesses share it. What only one of them can express stays its own.
	h.links(".codex/skills/shared", ".agents/skills/shared")
	h.links(".codex/AGENTS.md", ".agents/AGENTS.md")
	h.links(".claude/skills/linked", "elsewhere/linked")
	h.fileHas(".claude/agents/planner.md", "Plan carefully")
	h.fileHas(".claude/agents/reviewer.md", "permissionMode: plan")
	h.fileHas(".claude.json", "sk-real")
	h.fileLacks(".codex/config.toml", "server.js")
	h.ok("status", "--exit-code")

	h.unchanged(".", func() { h.ok("setup", "--no-cron").has("Already set up; everything is synced.") })

	// restore puts back every file and folder setup replaced.
	h.ok("restore", "latest")
	restored := h.tree(".")
	for path, content := range before {
		if strings.Contains(path, "/skills/") || strings.Contains(path, "/agents/") {
			if now := restored[path]; now != content {
				t.Errorf("%s was not restored: %q, want %q", path, now, content)
			}
		}
	}
	h.fileIs("dotfiles/CLAUDE.md", "# From my dotfiles\n")
}

// Harnesses are found by their executable. Amp has to be asked for, and OMP's
// `pi` alias is not Pi.
func TestSetupDetectsHarnesses(t *testing.T) {
	t.Parallel()
	h := newHome(t, executables()...)
	h.ok("setup", "--no-cron")
	for _, target := range harnesses {
		if target.key == "amp" {
			h.fileLacks(root, "name: amp")
			continue
		}
		h.fileHas(root, agentEntry(target.key))
	}
	h.ok("status", "--exit-code")

	h = newHome(t)
	h.fail(args("setup --no-cron"), "no supported agents detected on PATH")
	h.missing(".agents")
	h.script("bin/pi", "#!/bin/sh\necho omp/0.4.5\n")
	h.fail(args("setup --no-cron"), "no supported agents detected on PATH")
	h.script("bin/pi", "#!/bin/sh\necho 1.2.0\n")
	h.ok("setup", "--no-cron").has("Found 1 coding agent: pi")
}

func TestSetupRefusesToCopySecretsAndLinks(t *testing.T) {
	for name, server := range map[string]string{
		"flag and value": `"command": "node", "args": ["--token", "sk-live"]`,
		"flag=value":     `"command": "node", "args": ["--api-key=sk-live"]`,
		"query":          `"command": "node", "args": ["https://example.test/mcp?access_token=sk-live"]`,
		"header":         `"command": "node", "args": ["--header", "Authorization: Bearer sk-live"]`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHome(t, "claude")
			h.write(".claude.json", `{"mcpServers": {"private": {"type": "stdio", `+server+`}}}`)
			h.run("setup", "--no-cron").hasNot("sk-live")
			for path, content := range h.tree(".agents") {
				lacks(t, path, content, "sk-live", "name: private")
			}
			h.write(".claude.json", `{"mcpServers": {"private": {"type": "stdio", `+strings.ReplaceAll(server, "sk-live", "${KEY}")+`}}}`)
			h.ok("setup", "--no-cron")
			h.fileHas(root, "${KEY}")
		})
	}
	t.Run("link inside a skill", func(t *testing.T) {
		t.Parallel()
		h := newHome(t, "claude")
		h.skill(".claude/skills/native", "")
		h.write("secret.txt", "must not be copied\n")
		h.symlink(h.path("secret.txt"), ".claude/skills/native/secret-link")
		h.fail(args("setup --no-cron"), "refusing to import symlink")
		h.missing(".agents/skills/native")
	})
}

// Another machine: --from clones the config repository and --overlay starts it
// from a committed overlay.
func TestSetupFromRepository(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex")
	h.write("origin/tackroom.yaml", "version: 1\nagents: []\nmcp_servers:\n  - {name: browser, enabled: true, command: browser-mcp}\n  - {name: local, enabled: true, command: local-mcp}\n")
	h.write("origin/overlays/cloud.yaml", "mcp_servers:\n  - {name: browser, enabled: false, command: browser-mcp}\n")
	h.skill("origin/skills/sample", "")
	h.commit("origin", "config")
	from := []string{"setup", "--no-cron", "--from", h.path("origin"), "--overlay", "cloud"}
	h.unchanged(".", func() { h.ok(append(from, "--dry-run")...) })
	h.fail([]string{"setup", "--no-cron", "--from", h.path("origin"), "--overlay", "nope"}, "cloud")
	h.missing(".claude/skills")
	h.ok(from...)
	h.links(".claude/skills/sample", ".agents/skills/sample")
	h.fileHas(".codex/config.toml", "local-mcp")
	h.fileLacks(".codex/config.toml", "browser-mcp")
	h.missing(".agents/agents/architect.md") // a repository's own set gets no starter files
	h.fileHas(".agents/tackroom.local.yaml", "periodic_sync: false")

	h.skill("origin/skills/later", "")
	h.commit("origin", "later")
	h.ok("pull")
	h.links(".codex/skills/later", ".agents/skills/later")

	h = newHome(t, "claude")
	h.write("origin/tackroom.yaml", "version: 1\nagents: []\n")
	h.commit("origin", "config")
	h.write(".agents/notes.txt", "mine\n")
	h.unchanged(".agents", func() { h.fail([]string{"setup", "--no-cron", "--from", h.path("origin")}) })
}

// --review without a terminal asks in turn, and no answer means no.
func TestReviewWithoutATerminal(t *testing.T) {
	t.Parallel()
	review := func(answers string) *home {
		h := newHome(t, "claude", "codex")
		h.skill(".claude/skills/shared", "Claude's copy.")
		h.skill(".codex/skills/shared", "Codex's copy.")
		h.skill(".claude/skills/mine", "")
		h.write(".codex/agents/planner.toml", "name = \"planner\"\ndescription = \"Plans work\"\ndeveloper_instructions = \"Plan carefully\"\n")
		h.write(".claude.json", `{"mcpServers": {"local": {"type": "stdio", "command": "local-mcp", "env": {"TOKEN": "sk-real"}}}}`)
		h.unchanged(".", func() {
			h.ok("setup", "--review", "--dry-run", "--no-cron").has("needs review:", "skill shared [claude codex] (differ)", "role planner [codex]", "mcp local [claude]")
		})
		before := h.tree(".")
		h.runInput(answers, "setup", "--review", "--no-cron")
		for _, path := range []string{".codex/agents/planner.toml", ".claude/skills/shared/SKILL.md"} {
			if answers == "" && h.read(path) != before[path] {
				t.Errorf("no answer changed %s", path)
			}
		}
		return h
	}
	h := review("")
	h.missing(".agents/skills/mine", ".agents/skills/shared", ".agents/agents/planner.md", ".agents/.git")
	h.fileLacks(root, "local-mcp")

	h = review("y\nr\ny\ny\ny\ny\ny\ny\n")
	h.fileHas(".agents/skills/shared/SKILL.md", "Codex's copy.")
	h.fileHas(".agents/agents/planner.md", "Plan carefully")
	h.fileHas(root, "local-mcp", "TOKEN: ${TOKEN}")
	h.links(".codex/skills/mine", ".agents/skills/mine")

	h = review("y\ns\ny\ny\ny\ny\ny\n")
	h.missing(".agents/skills/shared")
	h.fileHas(".codex/skills/shared/SKILL.md", "Codex's copy.")
	newHome(t, "claude").ok("setup", "--review", "--dry-run", "--no-cron").has("no import candidates")
}

// --review asks per harness before it removes anything.
func TestReviewAsksBeforeRemoving(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"", "n\n", "y\n"} {
		h := newHome(t, "pi")
		h.configure("pi", "")
		h.write(".agents/agents/builder.md", sharedRoles["builder"])
		h.skill(".agents/skills/gone", "")
		h.exec("", "git", "-C", h.path(".agents"), "init", "-q")
		h.ok("sync")
		h.remove(".agents/skills/gone")
		h.skill(".agents/skills/new", "")
		h.replace(".agents/agents/builder.md", "Build it.", "Build it well.")
		h.replace(root, "detect: pi\n", "detect: pi\n    packages: []\n")
		h.write(".pi/agent/settings.json", `{"packages": ["npm:old@1.0.0"]}`)
		r := h.runInput(answer, "setup", "--review", "--no-cron")
		r.has("remove 1 skill(s) from "+h.path(".pi/agent/skills")+": gone", "overwrite 1 agent role(s)", "remove 1 Pi package declaration(s): npm:old@1.0.0")
		if answer == "" {
			r.has("skipped (no input")
		}
		h.links(".pi/agent/skills/new", ".agents/skills/new") // an addition needs no answer
		accepted := answer == "y\n"
		if h.exists(".pi/agent/skills/gone") == accepted || strings.Contains(h.read(".pi/agent/agents/builder.md"), "well") != accepted || strings.Contains(h.read(".pi/agent/settings.json"), "old") == accepted {
			t.Errorf("answer %q was not followed:\n%v", answer, h.tree(".pi"))
		}
	}
}

// commit commits everything in a repository under the home.
func (h *home) commit(dir, message string, env ...string) string {
	h.t.Helper()
	saved := h.env
	h.env = append(slices.Clone(saved), env...)
	defer func() { h.env = saved }()
	for _, line := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "--allow-empty", "-m", message}} {
		if r := h.exec("", append([]string{"git", "-C", h.path(dir)}, line...)...); r.code != 0 {
			h.t.Fatalf("%s: %s", r.command, r.all())
		}
	}
	return strings.TrimSpace(h.exec("", "git", "-C", h.path(dir), "rev-parse", "HEAD").out)
}
