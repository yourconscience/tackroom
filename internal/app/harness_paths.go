package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// harnessPaths says where one harness keeps its files. Paths are relative to
// Dir, except those that start with "~/".
type harnessPaths struct {
	// Dir is the harness's config folder; config_dir in an agent entry moves it.
	Dir string
	// DirEnv is the variable the harness itself reads to move Dir. Without one
	// a moved folder would never be read, so config_dir is refused.
	DirEnv string
	// FollowEnv is a variable in tackroom's own environment that moves the
	// default Dir, to its FollowSub subfolder when that is set.
	FollowEnv string
	FollowSub string

	Detect       string // executable; `detect` in an agent entry overrides it
	Skills       string // `skill_root` overrides it
	Roles        string // `agent_root` overrides it
	MCP          string
	MovedMCP     string // MCP when Dir is moved, for a file that is outside Dir by default
	Hooks        string // a folder for Pi and OMP, which take one file per hook
	Settings     string
	PluginConfig string // plugin enablement file when distinct from Settings
	RootDoc      string
	Plugins      string
}

// defaultHarnessPaths is the one place harness paths are written down. ""
// means tackroom writes no such file for the harness.
var defaultHarnessPaths = map[string]harnessPaths{
	// With CLAUDE_CONFIG_DIR set, .claude.json moves into that folder
	// (checked with Claude Code 2.1.348).
	agentClaudeCode: {
		Dir: "~/.claude", DirEnv: "CLAUDE_CONFIG_DIR", Detect: "claude",
		Skills: "skills", Roles: "agents", MCP: "~/.claude.json", MovedMCP: ".claude.json",
		Hooks: "settings.json", Settings: "settings.json", RootDoc: "CLAUDE.md", Plugins: "plugins",
	},
	agentCodex: {
		Dir: "~/.codex", DirEnv: "CODEX_HOME", Detect: "codex",
		Skills: "skills", Roles: "agents", MCP: "config.toml",
		Hooks: "hooks.json", Settings: "config.toml", RootDoc: "AGENTS.md", Plugins: "plugins",
	},
	agentDroid: {
		Dir: "~/.factory", Detect: "droid",
		Skills: "skills", Roles: "droids", MCP: "mcp.json", Hooks: "hooks.json", RootDoc: "AGENTS.md",
	},
	agentOMP: {
		Dir: "~/.omp/agent", Detect: "omp",
		Skills: "skills", Roles: "agents", MCP: "mcp.json",
		// A hook discovery folder; pre and post only group files, so either
		// works for session events.
		Hooks: "hooks/post", Settings: "config.yml", RootDoc: "AGENTS.md",
	},
	agentOpenCode: {
		Dir: "~/.config/opencode", FollowEnv: "XDG_CONFIG_HOME", FollowSub: "opencode", Detect: "opencode",
		Skills: "skills", Roles: "agents", MCP: "opencode.json",
	},
	agentPi: {
		Dir: "~/.pi/agent", DirEnv: "PI_CODING_AGENT_DIR", Detect: "pi",
		Skills: "skills", Roles: "agents", MCP: "mcp.json",
		Hooks: "extensions", Settings: "settings.json", RootDoc: "AGENTS.md",
	},
	agentQwenCode: {
		Dir: "~/.qwen", Detect: "qwen",
		Skills: "skills", Roles: "agents", MCP: "settings.json", Hooks: "settings.json", RootDoc: "QWEN.md",
	},
	agentCursor: {
		Dir: "~/.cursor", Detect: "cursor-agent",
		Skills: "skills", Roles: "agents", MCP: "mcp.json", Hooks: "hooks.json",
	},
	agentDevin: {
		Dir: "~/.config/devin", Detect: "devin",
		Skills: "skills", MCP: "mcp_config.json", RootDoc: "AGENTS.md",
	},
	agentGemini: {
		Dir: "~/.gemini", Detect: "gemini",
		Skills: "skills", Roles: "agents", MCP: "settings.json", Hooks: "settings.json", RootDoc: "GEMINI.md",
	},
	// tackroom.json is the hook file tackroom owns in Copilot's and Grok
	// Build's hooks folders; other files there are left alone.
	agentCopilot: {
		Dir: "~/.copilot", DirEnv: "COPILOT_HOME", FollowEnv: "COPILOT_HOME", Detect: "copilot",
		Skills: "skills", Roles: "agents", MCP: "mcp-config.json", Hooks: "hooks/tackroom.json", RootDoc: "copilot-instructions.md",
	},
	agentGrok: {
		Dir: "~/.grok", DirEnv: "GROK_HOME", FollowEnv: "GROK_HOME", Detect: "grok",
		Skills: "skills", Roles: "agents", MCP: "config.toml", Hooks: "hooks/tackroom.json", RootDoc: "AGENTS.md",
	},
	agentDSH: {
		Dir: "~/.dsh", DirEnv: "DSH_HOME", FollowEnv: "DSH_HOME", Detect: "dsh",
		Skills: "skills", MCP: "cordis.patch.yml", RootDoc: "AGENTS.md",
	},
	// Antigravity App and Antigravity CLI share ~/.gemini/config
	// (https://antigravity.google/docs/skills). ~/.gemini/GEMINI.md is Gemini
	// CLI's file too; both adapters write the same link. ~/.gemini/AGENTS.md is
	// not used: agy loads it next to GEMINI.md, so both would inject the same
	// text.
	agentAgy: {
		Dir: "~/.gemini", Detect: "agy",
		Skills: "config/skills", Roles: "config/agents", MCP: "config/mcp_config.json", Hooks: "config/hooks.json",
		Settings: "antigravity-cli/settings.json", PluginConfig: "config/config.json", RootDoc: "GEMINI.md", Plugins: "config/plugins",
	},
	// https://github.com/MoonshotAI/kimi-code/blob/main/docs/en/configuration/data-locations.md
	agentKimi: {
		Dir: "~/.kimi-code", DirEnv: "KIMI_CODE_HOME", FollowEnv: "KIMI_CODE_HOME", Detect: "kimi",
		Skills: "skills", Roles: "agents", MCP: "mcp.json", Hooks: "config.toml",
	},
	// The app has no executable on PATH and keeps one settings document; its
	// skills come from the folder that document names.
	agentOuroboros: {
		Dir: "~/Ouroboros", DirEnv: "OUROBOROS_APP_ROOT", FollowEnv: "OUROBOROS_APP_ROOT",
		Skills: tackroomSkillsPathValue, MCP: "data/settings.json",
	},
	// ampSettingsPath picks between this settings.json, settings.jsonc and a
	// .amp folder in the config root.
	agentAmp: {
		Dir: "~/.config/amp", Detect: "amp",
		Skills: tackroomSkillsPathValue, MCP: "settings.json", RootDoc: "AGENTS.md",
	},
}

// harnessName is the harness an agent entry configures: `harness`, or the
// entry's name.
func (a agentConfig) harnessName() string {
	if a.Harness != "" {
		return normalizeAgentName(a.Harness)
	}
	return normalizeAgentName(a.Name)
}

// agent returns the configured entry with this name. A harness the config does
// not list gets its defaults.
func (cfg config) agent(name string) agentConfig {
	name = normalizeAgentName(name)
	for _, agent := range cfg.Agents {
		if normalizeAgentName(agent.Name) == name {
			return agent
		}
	}
	return agentConfig{Name: name}
}

// agentsOf returns the configured entries of one harness.
func (cfg config) agentsOf(harness string) []agentConfig {
	var agents []agentConfig
	for _, agent := range cfg.Agents {
		if agent.harnessName() == harness {
			agents = append(agents, agent)
		}
	}
	return agents
}

// moved reports whether config_dir points away from the harness's own default
// folder, so the harness needs DirEnv to find it.
func (a agentConfig) moved(home string) bool {
	return a.ConfigDir != "" && homePath(a.ConfigDir, home) != homePath(defaultHarnessPaths[a.harnessName()].Dir, home)
}

// paths returns the agent's paths made absolute.
func (a agentConfig) paths(home string) harnessPaths {
	p := defaultHarnessPaths[a.harnessName()]
	dir := harnessDir(a.harnessName(), home)
	if a.ConfigDir != "" {
		dir = homePath(a.ConfigDir, home)
	}
	if a.moved(home) && p.MovedMCP != "" {
		p.MCP = p.MovedMCP
	}
	p.Dir = dir
	for _, path := range []*string{&p.Skills, &p.Roles, &p.MCP, &p.Hooks, &p.Settings, &p.PluginConfig, &p.RootDoc, &p.Plugins} {
		switch {
		case *path == "":
		case strings.HasPrefix(*path, "~/"):
			*path = homePath(*path, home)
		default:
			*path = filepath.Join(dir, *path)
		}
	}
	return p
}

// harnessDir is the config folder of a harness whose entry does not move it.
func harnessDir(harness string, home string) string {
	p := defaultHarnessPaths[harness]
	if p.FollowEnv != "" {
		if env := strings.TrimSpace(os.Getenv(p.FollowEnv)); env != "" {
			return filepath.Join(env, p.FollowSub)
		}
	}
	return homePath(p.Dir, home)
}

// homePath makes a ~ path absolute and cleans it. Unlike expandPath it follows
// no harness variable: config_dir says where the folder is.
func homePath(path string, home string) string {
	if rest, ok := strings.CutPrefix(path+"/", "~/"); ok {
		return filepath.Join(home, rest)
	}
	return filepath.Clean(path)
}

// settled returns the entry with the folder and roots it ends up with.
//
// In a session of a second account the harness's variable names that account's
// folder. An entry without config_dir then keeps the usual folder instead of
// following the variable into the other entry's.
//
// With config_dir, roots that are unset or still the harness's usual ones, as
// setup writes them, move along: the harness would not read the old ones.
func (cfg config) settled(agent agentConfig, home string) agentConfig {
	harness := agent.harnessName()
	defaults := defaultHarnessPaths[harness]
	if agent.ConfigDir == "" && defaults.FollowEnv != "" {
		for _, other := range cfg.agentsOf(harness) {
			if other.moved(home) && other.paths(home).Dir == harnessDir(harness, home) {
				agent.ConfigDir = defaults.Dir
			}
		}
	}
	if agent.ConfigDir == "" {
		agent.SkillRoot, agent.AgentRoot = expandPath(agent.SkillRoot, home), expandPath(agent.AgentRoot, home)
		return agent
	}
	root := func(set, usual, moved string) string {
		if set == "" || homePath(set, home) == homePath(usual, home) {
			return moved
		}
		return homePath(set, home)
	}
	paths, usual := agent.paths(home), defaultAgentConfig(harness)
	agent.SkillRoot = root(agent.SkillRoot, usual.SkillRoot, paths.Skills)
	agent.AgentRoot = root(agent.AgentRoot, usual.AgentRoot, paths.Roles)
	return agent
}

// defaultAgentConfig is the entry setup writes for a harness.
func defaultAgentConfig(harness string) agentConfig {
	p := defaultHarnessPaths[harness]
	inDir := func(path string) string {
		if path == "" || strings.HasPrefix(path, "~/") {
			return path
		}
		return p.Dir + "/" + path
	}
	return agentConfig{Name: harness, Enabled: true, SkillRoot: inDir(p.Skills), AgentRoot: inDir(p.Roles), Detect: p.Detect}
}

// validateAgentHarness checks `harness` and `config_dir` of cfg.Agents[i]. An
// entry with config_dir must have a folder and roots of its own. Before the
// local overlay is merged, an entry there can leave out the harness it is of.
func validateAgentHarness(cfg *config, i int, home string, merged bool) error {
	agent := &cfg.Agents[i]
	agent.Harness = normalizeAgentName(agent.Harness)
	agent.ConfigDir = strings.TrimSpace(agent.ConfigDir)
	for _, other := range cfg.Agents[:i] {
		if other.ConfigDir == "" && agent.ConfigDir == "" {
			continue
		}
		mine, theirs := cfg.settled(*agent, home), cfg.settled(other, home)
		for _, pair := range [][3]string{
			{"config_dir", mine.paths(home).Dir, theirs.paths(home).Dir},
			{"skill_root", mine.SkillRoot, theirs.SkillRoot},
			{"agent_root", mine.AgentRoot, theirs.AgentRoot},
		} {
			if pair[1] != "" && (pair[1] == pair[2] || sameResolvedPath(pair[1], pair[2])) {
				return fmt.Errorf("config agents %s and %s both use %s; give each its own %s", other.Name, agent.Name, pair[1], pair[0])
			}
		}
	}
	if agent.Harness == "" && agent.ConfigDir == "" {
		return nil
	}
	paths, ok := defaultHarnessPaths[agent.harnessName()]
	if !ok && agent.Harness == "" && !merged {
		return nil
	}
	if !ok {
		return fmt.Errorf("config agent %s names unknown harness %q", agent.Name, agent.harnessName())
	}
	if _, taken := defaultHarnessPaths[agent.Name]; taken && agent.Name != agent.harnessName() {
		return fmt.Errorf("config agent %s has the name of another harness than %s; give it a name of its own", agent.Name, agent.harnessName())
	}
	if agent.ConfigDir == "" {
		if agent.Name != agent.harnessName() {
			return fmt.Errorf("config agent %s needs a config_dir, or it would write to the files of %s", agent.Name, agent.harnessName())
		}
		return nil
	}
	if paths.DirEnv == "" {
		return fmt.Errorf("config agent %s: config_dir is not supported for %s, which has no setting tackroom knows that moves its config folder", agent.Name, agent.harnessName())
	}
	if !filepath.IsAbs(homePath(agent.ConfigDir, home)) {
		return fmt.Errorf("config agent %s: config_dir %q must be an absolute path or start with ~/", agent.Name, agent.ConfigDir)
	}
	return nil
}
