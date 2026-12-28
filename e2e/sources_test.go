package e2e

import (
	"strings"
	"testing"
	"time"
)

// upstream is a Git repository of skills whose first commit is ten days old
// and whose second, which changes tdd, is from today.
func (h *home) upstream(dir string) (url, old, latest string) {
	h.t.Helper()
	h.skill(dir+"/skills/eng/tdd", "Old tdd.")
	h.skill(dir+"/skills/eng/grill", "Grill.")
	h.skill(dir+"/skills/misc/notes", "Notes.")
	h.write(dir+"/skills/misc/notes/extra.txt", "extra\n")
	h.skill(dir+"/.hidden/skills/secret", "Never offered.")
	old = h.commit(dir, "old", at(10)...)
	h.skill(dir+"/skills/eng/tdd", "New tdd.")
	h.remove(dir + "/skills/misc/notes/extra.txt")
	return "file://" + h.path(dir), old, h.commit(dir, "new", at(0)...)
}

// at is the Git environment of a commit made some days ago.
func at(days int) []string {
	stamp := time.Now().AddDate(0, 0, -days).Format(time.RFC3339)
	return []string{"GIT_AUTHOR_DATE=" + stamp, "GIT_COMMITTER_DATE=" + stamp}
}

func TestSkillSourcePinAndUpdate(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "codex")
	h.configure("claude,codex", "external_skills: [] # a comment\n")
	url, old, latest := h.upstream("up")

	h.unchanged(".agents", func() {
		h.fail([]string{"skill", "sources", "add", url}, "--skills a,b or --all", "grill", "notes", "tdd").hasNot("secret")
		h.fail([]string{"skill", "sources", "add", url, "--skills", "nope"}, "nope")
	})
	// The pin is the newest commit past the cooldown, not today's.
	h.ok("skill", "sources", "add", url, "--skills", "tdd,notes")
	h.fileHas(root, "url: "+url, "materialize: true", "detect: codex", "- tdd")
	h.fileHas(".agents/tackroom.lock", old)
	h.fileHas(".agents/skills/tdd/SKILL.md", "Old tdd.")
	h.links(".claude/skills/tdd", ".agents/skills/tdd")
	h.links(".codex/skills/notes", ".agents/skills/notes")
	h.missing(".agents/skills/grill")
	h.fail([]string{"skill", "sources", "add", url, "--skills", "tdd"}, "already in tackroom.yaml")
	h.ok("skill", "list").has("tdd", old[:7])
	h.ok("skill", "info", "tdd").has(old[:7])
	h.ok("skill", "sources").has(url)
	h.ok("status", "--exit-code")

	// Another skill of the same name is refused; the user's own files stay.
	h.write(".agents/skills/mine.txt", "mine\n")
	h.fail(args("skill update missing"), `unknown external source "missing"`, "up")
	h.ok("sync")
	h.fileHas(".agents/tackroom.lock", old) // only update moves a pin
	h.ok("skill", "update", "up", "--allow-fresh")
	h.fileHas(".agents/tackroom.lock", latest)
	h.fileHas(".agents/skills/tdd/SKILL.md", "New tdd.")
	h.missing(".agents/skills/notes/extra.txt")
	h.fileIs(".agents/skills/mine.txt", "mine\n")

	// One harness can be left out of a source.
	h.replace(root, "materialize: true", "materialize: true\n    exclude_agents: [claude]")
	h.ok("sync")
	h.missing(".claude/skills/tdd")
	h.links(".codex/skills/tdd", ".agents/skills/tdd")
	h.ok("status", "--exit-code")

	// Without the upstream, the committed copies do. A copy that is missing
	// too is an error.
	h.replace(root, "materialize: true\n    exclude_agents: [claude]", "materialize: true")
	h.remove(".agents/external")
	h.must(renamed(h, "up", "gone"))
	h.ok("sync")
	h.links(".claude/skills/tdd", ".agents/skills/tdd")
	h.fileHas(".agents/tackroom.lock", latest)
	h.remove(".agents/skills/tdd")
	h.fail(args("sync"), "clone external up")
	h.must(renamed(h, "gone", "up"))
	h.ok("sync")

	h.remove(".agents/skills/tdd")
	h.ok("sync", "--json").json().at("synced").is(true) // progress stays off stdout
	h.fileHas(".agents/skills/tdd/SKILL.md", "New tdd.")

	// Dropping a skill, then the source, removes what it owned and no more.
	h.replace(root, "- notes\n", "")
	h.ok("sync")
	h.missing(".agents/skills/notes", ".claude/skills/notes")
	h.configure("claude,codex", "")
	h.ok("sync")
	h.missing(".agents/skills/tdd", ".codex/skills/tdd")
	h.links(".codex/skills/sample", ".agents/skills/sample")
	h.fileLacks(".agents/tackroom.lock", latest)
}

func TestSkillSourceLatestAndAll(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	url, _, latest := h.upstream("up")
	h.ok("skill", "sources", "add", url, "--all", "--latest", "--allow-fresh", "--no-sync")
	h.fileHas(".agents/tackroom.lock", latest, "grill", "notes", "tdd")
	h.fileLacks(root, "skills: [", "secret", "- tdd")
	h.missing(".claude/skills/tdd")
}

// A head younger than 72 hours waits, says so, and --allow-fresh lets it in.
func TestCooldown(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	local, old, latest := h.upstream("up")
	// Local sources have no cooldown, so Git maps a remote URL to this one.
	const url = "https://git.example.com/acme/up"
	h.env = []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url." + local + ".insteadOf", "GIT_CONFIG_VALUE_0=" + url}
	h.ok("skill", "sources", "add", url, "--skills", "tdd")
	h.run("skill", "update").has("cooldown", "--allow-fresh")
	h.fileHas(".agents/tackroom.lock", "commit: "+old)
	h.fileHas(".claude/skills/tdd/SKILL.md", "Old tdd.")
	h.ok("status", "--exit-code").has("cooldown")
	h.run("skill", "update", "--allow-fresh=nope").has(`nothing in cooldown is named "nope"`)
	h.fileHas(".agents/tackroom.lock", "commit: "+old)
	h.ok("skill", "update", "--allow-fresh")
	h.fileHas(".agents/tackroom.lock", "commit: "+latest)
	h.fileHas(".claude/skills/tdd/SKILL.md", "New tdd.")
}

func TestSkillSourceCollisions(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	url, old, _ := h.upstream("up")
	h.skill(".agents/skills/grill", "My own grill.")
	h.unchanged(".agents", func() {
		h.fail([]string{"skill", "sources", "add", url, "--skills", "grill"}, "differs")
	})
	// An identical copy, as `npx skills add` leaves it, is adopted.
	h.skill(".agents/skills/grill", "Grill.")
	h.ok("skill", "sources", "add", url, "--skills", "grill")
	h.fileHas(".agents/tackroom.lock", old)

	// Declared by hand over an own skill, or twice: both sides are named.
	h.skill(".agents/skills/tdd", "My own tdd.")
	h.replace(root, "- grill\n", "- grill\n      - tdd\n")
	h.fail(args("sync"), "collides with unrelated canonical skill", h.path(".agents/skills/tdd"))
	h.fileHas(".agents/skills/tdd/SKILL.md", "My own tdd.")
	h.replace(root, "      - tdd\n", "")
	h.ok("sync")
	other, _, _ := h.upstream("other")
	h.replace(root, "external_skills:\n", "external_skills:\n  - {url: \""+other+"\", branch: main, skill_dir: skills/eng, skills: [grill]}\n")
	h.fail(args("sync"), "external Git \""+other+"\"", "collides with local skills")
	h.replace(root, "materialize: true", "materialize: false")
	h.remove(".agents/skills/grill")
	h.fail(args("sync"), "external Git \""+other+"\"", "external Git \""+url+"\"")
	// Two repositories of one name, in any case, need a name each.
	third, _, _ := h.upstream("elsewhere/UP")
	h.replace(root, other, third)
	h.fail(args("sync"), "name:")
	h.replace(root, "- {url:", "- {name: ../x, url:")
	h.fail(args("sync"), "safe repo name")
}

// A source whose URL or branch changed must not take over another's skills.
func TestSkillSourceIdentity(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	url, old, _ := h.upstream("one/up")
	other, _, _ := h.upstream("two/up")
	h.ok("skill", "sources", "add", url, "--skills", "tdd")
	h.replace(root, url, other)
	h.fail(args("sync"))
	h.fileHas(".agents/skills/tdd/SKILL.md", "Old tdd.")
	h.replace(root, other, url)
	h.replace(root, "branch: main", "branch: main\n    name: named")
	h.ok("sync")
	h.fileHas(".agents/tackroom.lock", old) // a new name keeps the pin

	// Two entries that claim one skill, and an entry without a source.
	lock := h.read(".agents/tackroom.lock")
	entry := lock[strings.Index(lock, "    - name:"):]
	h.write(".agents/tackroom.lock", lock+strings.NewReplacer("named", "copy", "one/up", "three/up").Replace(entry))
	h.fail(args("sync"), "tdd")
	h.fileHas(".agents/skills/tdd/SKILL.md", "Old tdd.")
	// A leftover entry of a source that is no longer declared gives way.
	h.configure("claude", "")
	h.write(".agents/tackroom.lock", strings.NewReplacer(old, strings.Repeat("0", 40), "named", "up").Replace(lock))
	h.ok("skill", "sources", "add", url, "--skills", "tdd")
	h.fileHas(".agents/tackroom.lock", old)
	h.fileLacks(".agents/tackroom.lock", strings.Repeat("0", 40))
}

// A source without materialize is linked from the cache. Its folder must exist
// and hold what the list names.
func TestDirectSkillSource(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	url, _, _ := h.upstream("up")
	source := func(fields string) {
		h.configure("claude", "external_skills:\n  - {url: \""+url+"\", branch: main, "+fields+"}\n")
	}
	source("skill_dir: skills/eng, skills: [tdd]")
	h.ok("sync", "--allow-fresh")
	h.links(".claude/skills/tdd", ".agents/external/up/skills/eng/tdd")
	h.missing(".agents/skills/tdd", ".claude/skills/grill")
	h.ok("status", "--exit-code")
	h.ok("doctor", "audit").has("skipped: not in skills allowlist")
	source("skill_dirs: [skills/eng, skills/misc], skills: [tdd]")
	h.ok("doctor", "audit").has("unselected external skill skipped")
	for fields, want := range map[string]string{
		"skill_dir: wrong":   `"wrong" not found`,
		"skill_dir: .github": `".github" not found`,
	} {
		source(fields)
		h.run("sync").has("skipped external up", want)
		h.missing(".claude/skills/tdd")
	}
	source("skill_dir: skills/eng, skills: [nope]")
	h.fail(args("sync"), `allowlisted skill "nope" not found`)
	h.remove(".agents/tackroom.lock")
	source("skill_dir: skills/eng")
	h.fail(args("doctor"), "unpinned")
	h.run("doctor", "audit").has("not pinned")

	// Materialized now: a link that still points into the cache is wrong.
	source("skill_dir: skills/eng, skills: [tdd], materialize: true")
	h.ok("sync", "--allow-fresh")
	h.links(".claude/skills/tdd", ".agents/skills/tdd")
	h.remove(".claude/skills/tdd")
	h.symlink(h.path(".agents/external/up/skills/eng/tdd"), ".claude/skills/tdd")
	h.fail(args("doctor"), "claude/tdd is linked directly from")
}

// Without folders named, a repository is one skill in skill/ or a set in
// skills/, on main. One with neither is an error.
func TestSkillSourceDefaults(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.write("solo/skill/SKILL.md", "---\nname: solo\ndescription: One skill.\n---\n")
	h.commit("solo", "one", at(10)...)
	h.skill("set/skills/first", "")
	h.commit("set", "one", at(10)...)
	h.mkdir("empty/skills")
	h.write("empty/skills/README.txt", "none\n")
	h.commit("empty", "one", at(10)...)
	h.configure("claude", "external_skills:\n  - {url: \"file://"+h.path("solo")+"\", skill_dir: skill}\n  - {url: \"file://"+h.path("set")+"\"}\n")
	h.ok("sync")
	h.links(".claude/skills/solo", ".agents/external/solo/skill")
	h.links(".claude/skills/first", ".agents/external/set/skills/first")
	h.configure("claude", "external_skills:\n  - {url: \"file://"+h.path("empty")+"\"}\n")
	h.fail(args("sync"), "no skills found")
}

// Every way to name a GitHub repository ends in the same entry.
func TestSkillSourceForms(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.upstream("gh/acme/pack")
	h.env = []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url.file://" + h.path("gh") + "/.insteadOf", "GIT_CONFIG_VALUE_0=https://github.com/"}
	for source, dir := range map[string]string{
		"acme/pack":                                         "skills/eng",
		"https://github.com/acme/pack.git":                  "skills/eng",
		"git@github.com:acme/pack.git":                      "skills/eng",
		"acme/pack/skills/eng":                              "skills/eng",
		"acme/pack/skills/eng/tdd":                          "skills/eng",
		"https://github.com/acme/pack/tree/main/skills/eng": "skills/eng",
	} {
		h.remove(".agents")
		h.configure("claude", "")
		h.ok("skill", "sources", "add", source, "--skills", "tdd")
		h.fileHas(root, "url: https://github.com/acme/pack\n", "- "+dir, "- tdd")
		h.links(".claude/skills/tdd", ".agents/skills/tdd")
	}
	for _, bad := range []string{"pack", "acme/pack/../x", `acme/pack/x\y`, "https://github.com/acme/pack/tree/main/../../x"} {
		h.unchanged(".agents", func() { h.fail([]string{"skill", "sources", "add", bad, "--all"}, "source") })
	}
	// Credentials in an address are not repeated.
	h.fail(args("setup --no-cron --from https://me:sk-live@git.example.com/x?token=sk-live"), "git.example.com").hasNot("sk-live")
}

const manifestHead = `"$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json", `

// The MCP servers of an agent-plugins-spec source arrive with mcp: true.
func TestPluginSpecServers(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude", "pi")
	h.skill("plug/skills/helper", "")
	h.script("plug/bin/server", "#!/bin/sh\n")
	h.write("plug/plugin.json", `{`+manifestHead+`"name": "acme.tools", "version": "1.2.0", "author": {"name": "A"}, "engines": {}, "extensions": "x"}`)
	h.write("plug/mcp.json", `{"$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json", "mcpServers": {
		"good": {"type": "stdio", "command": "./bin/server", "args": ["${PLUGIN_DATA}/db", "${PLUGIN_ROOT}/c.json", "${OTHER}"], "env": {"STATE": "${PLUGIN_DATA}/state"}},
		"taken": {"type": "stdio", "command": "node"},
		"with-cwd": {"type": "stdio", "command": "node", "cwd": "${PLUGIN_ROOT}"},
		"reserved": {"type": "stdio", "command": "node", "env": {"PLUGIN_ROOT": "/x"}},
		"remote": {"type": "streamable-http", "url": "https://api.example.com/mcp"},
		"escape": {"type": "stdio", "command": "../../etc/passwd"},
		"My.Server": {"type": "stdio", "command": "node"}}}`)
	h.commit("plug", "one", at(10)...)
	config := func(mcp string) {
		h.configure("claude,pi", "mcp_servers:\n  - {name: taken, enabled: true, command: mine-mcp}\nexternal_skills:\n  - {url: \"file://"+h.path("plug")+"\", branch: main, skill_dir: skills, mcp: "+mcp+"}\n")
	}
	config("false")
	h.ok("sync")
	h.links(".claude/skills/helper", ".agents/external/plug/skills/helper")
	h.json(".claude.json").at("mcpServers", "good").is(nil)

	config("true")
	h.ok("sync").has("cwd", "transport")
	servers := h.json(".claude.json").at("mcpServers")
	pluginRoot := h.path(".agents/external/plug")
	good := servers.at("good")
	good.at("command").is(pluginRoot + "/bin/server")
	good.at("args", 1).is(pluginRoot + "/c.json")
	good.at("args", 2).is("${OTHER}")
	good.at("env", "PLUGIN_ROOT").is(pluginRoot)
	data, _ := good.at("env", "PLUGIN_DATA").v.(string)
	if data == "" || strings.HasPrefix(data, pluginRoot) {
		t.Errorf("PLUGIN_DATA = %q, want a folder outside the checkout", data)
	}
	good.at("args", 0).is(data + "/db")
	good.at("env", "STATE").is(data + "/state")
	servers.at("taken", "command").is("mine-mcp")
	if servers.len() != 2 {
		t.Errorf("servers = %s, want good and taken only", servers)
	}
	h.fileHas(".pi/agent/mcp.json", "bin/server")
}

// Only a manifest that follows the spec makes a source a plugin.
func TestPluginSpecManifest(t *testing.T) {
	for name, manifest := range map[string]string{
		"no schema":            `{"name": "x"}`,
		"other schema":         `{"$schema": "https://example.com/x.json", "name": "x"}`,
		"no name":              `{"$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"}`,
		"uppercase name":       `{` + manifestHead + `"name": "My-Plugin"}`,
		"leading hyphen":       `{` + manifestHead + `"name": "-x"}`,
		"double hyphen":        `{` + manifestHead + `"name": "a--b"}`,
		"double period":        `{` + manifestHead + `"name": "a..b"}`,
		"unknown author field": `{` + manifestHead + `"name": "x", "author": {"name": "A", "twitter": "@a"}}`,
		"other mcp schema":     "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHome(t, "claude")
			schema := "1.0.0"
			if manifest == "" {
				manifest, schema = `{`+manifestHead+`"name": "x"}`, "2.0.0"
			}
			h.skill("plug/skills/helper", "")
			h.write("plug/plugin.json", manifest)
			h.write("plug/mcp.json", `{"$schema": "https://agent-plugins.org/schemas/`+schema+`/mcp.schema.json", "mcpServers": {"s": {"type": "stdio", "command": "node"}}}`)
			h.commit("plug", "one", at(10)...)
			h.configure("claude", "external_skills:\n  - {url: \"file://"+h.path("plug")+"\", branch: main, skill_dir: skills, mcp: true}\n")
			h.run("sync")
			h.fileLacks(".claude.json", `"node"`)
		})
	}
}

// Skill sources other tools installed are listed, each with how to add it.
func TestInstalledSources(t *testing.T) {
	t.Parallel()
	h := newHome(t, "claude")
	h.configure("claude", "")
	plugins := h.path(".claude/plugins")
	h.write(".claude/plugins/known_marketplaces.json", `{"official": {"source": {"source": "github", "repo": "anthropics/claude-plugins-official"}, "installLocation": "`+plugins+`/marketplaces/official"}}`)
	h.write(".claude/plugins/marketplaces/official/.claude-plugin/marketplace.json", `{"plugins": [
		{"name": "superpowers", "source": {"source": "url", "url": "https://github.com/obra/superpowers.git"}},
		{"name": "frontend", "source": "./plugins/frontend"},
		{"name": "no-skills", "source": {"source": "github", "repo": "x/mcp-only"}}]}`)
	h.write(".claude/plugins/installed_plugins.json", `{"version": 2, "plugins": {"superpowers@official": [{"installPath": "`+plugins+`/cache/a"}], "frontend@official": [{"installPath": "`+plugins+`/cache/b"}], "no-skills@official": [{"installPath": "`+plugins+`/cache/c"}]}}`)
	h.skill(".claude/plugins/cache/a/skills/superpowers", "")
	h.skill(".claude/plugins/cache/b/skills/frontend", "")
	h.write(".claude/plugins/cache/c/.mcp.json", "{}")
	h.write(".agents/.skill-lock.json", `{"version": 3, "skills": {"tdd": {"source": "mattpocock/skills", "sourceType": "github"}, "grill-me": {"source": "mattpocock/skills", "sourceType": "github"}, "docs": {"source": "mintlify/bun.com", "sourceType": "mintlify"}, "odd": {"source": "a/b;touch x", "sourceType": "github"}}}`)
	h.ok("skill", "sources").has(
		"anthropics/claude-plugins-official/plugins/frontend", "Claude Code plugin frontend@official",
		"mattpocock/skills", "npx skills (grill-me, tdd)",
		"obra/superpowers", "Claude Code plugin superpowers@official", "'a/b;touch x'").hasNot("mcp-only", "mintlify")

	// Adding one that Claude Code has as a plugin leaves Claude Code out.
	h.upstream("gh/obra/superpowers")
	h.env = []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url.file://" + h.path("gh") + "/.insteadOf", "GIT_CONFIG_VALUE_0=https://github.com/"}
	h.ok("skill", "sources", "add", "obra/superpowers", "--skills", "tdd").has("already has this source as plugin superpowers@official")
	h.fileHas(root, "exclude_agents:\n      - claude")
	h.missing(".claude/skills/tdd")
}
