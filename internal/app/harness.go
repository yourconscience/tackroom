package app

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/yourconscience/tackroom/internal/agentrole"
)

// skillsKind describes how an agent discovers skills from tackroom.
type skillsKind int

const (
	// skillsSymlink means tackroom creates symlinks in the agent's skill root.
	skillsSymlink skillsKind = iota
	// skillsConfigDriven means the agent reads skills from a config-driven
	// shared path (e.g. Amp's amp.skills.path).
	// Inspect and setup are handled by custom functions on the harness.
	skillsConfigDriven
)

// rootInstructionsCapability describes the agent's root instructions file:
// a symlink to AGENTS.md, or, when the config lists instructions, a file
// tackroom composes from AGENTS.md and those files. Its path is the harness's
// RootDoc in defaultHarnessPaths.
type rootInstructionsCapability struct {
	Expected func(repoRoot string) string // target path, e.g. <config-root>/AGENTS.md
	// Imports means the agent expands `@path` lines, so the composed file
	// imports its sources instead of copying them and stays live.
	Imports bool
	// NoSetupImport keeps setup from importing this file into a new
	// AGENTS.md, for files that agents seed with their own defaults.
	NoSetupImport bool
}

// doctorCheck is a named health check contributed by a harness.
type doctorCheck struct {
	Name string
	Run  func(repoRoot, home string, cfg config) checkResult
}

// inspectSkillsFunc is the signature for config-driven skill inspection.
// Only used when Skills == skillsConfigDriven.
type inspectSkillsFunc func(agent agentConfig, expected map[string]string, agentsSkillRoot string, cfg config, home string) (agentReport, error)

// setupFunc is the signature for agent-specific config patching during setup.
type setupFunc func(home string, repoRoot string, cfg config) (bool, error)

// harness is the central descriptor for a coding agent integration.
// All feature dispatch reads capability fields instead of switching on agent names.
type harness struct {
	// DisplayName is the human-facing product name, used by the dashboard and
	// other surfaces that show a friendly name rather than the config key.
	DisplayName string

	// Detect validates an executable after the generic PATH lookup.
	// nil means the executable's presence is sufficient.
	Detect func(executable string) bool

	// Skills integration mode.
	Skills skillsKind
	// InspectSkills is called instead of the generic symlink inspector
	// when Skills == skillsConfigDriven.
	InspectSkills inspectSkillsFunc
	// SkillsNativeRoot, when non-nil and returning true, marks that this
	// harness reads tackroom skills directly from the config root, so no
	// per-harness skill mirror is created. Only consulted for skillsSymlink
	// harnesses.
	SkillsNativeRoot func(repoRoot string, home string) bool
	// Setup patches the agent's config during `tackroom setup`.
	// nil means no patching needed.
	Setup setupFunc

	// MCP holds the MCP config target. nil = no MCP support.
	MCP *mcpTarget
	// roles holds the agent role rendering capability. nil = no role support.
	roles agentrole.Renderer
	// Hooks holds the hook config target. nil = no hook support.
	Hooks *hookTarget

	// Settings holds a native settings file tackroom patches key by key.
	// nil = no settings support.
	Settings *settingsTarget

	// RootInstructions describes a root instructions symlink. nil = none.
	RootInstructions *rootInstructionsCapability

	// DetectHome detects a harness that has no executable on PATH; it is
	// consulted when the agent config names no Detect executable.
	DetectHome func(agent agentConfig, home string) bool
	// ApplyRoles writes roles for a harness that keeps them as rows of a
	// settings document rather than files. nil = file roles via roles.
	ApplyRoles func(report agentReport, repoRoot, home string, agent agentConfig) error

	// IntegrationNote is printed in status/sync reports for this agent.
	// Empty string = no note.
	IntegrationNote string

	// doctorChecks are agent-specific health checks appended to `tackroom doctor`.
	doctorChecks []doctorCheck

	// TrailerExample is the Co-authored-by trailer this agent's bot produces.
	// Used by commit-msg hook tests to validate coverage.
	TrailerExample string
}

// harnesses maps agent name to its harness descriptor.
// Built at init time with current behavior encoded declaratively.
var harnesses map[string]*harness
var harnessesOnce sync.Once

func initHarnesses() {
	harnesses = map[string]*harness{
		"amp": {
			DisplayName: "Amp",
			Skills:      skillsConfigDriven,
			InspectSkills: func(agent agentConfig, expected map[string]string, agentsSkillRoot string, cfg config, home string) (agentReport, error) {
				return inspectAmpAgent(agent, expected, agentsSkillRoot, cfg, home)
			},
			Setup: func(home string, repoRoot string, _ config) (bool, error) {
				return patchAmpConfig(home, repoRoot)
			},
			MCP: mcpTargetPtr(mcpTarget{
				agentName:  "amp",
				configPath: ampSettingsPath,
				inspect:    inspectJSONMCPServer,
				patch:      patchJSONMCPServer,
				remove:     removeJSONMCPServer,
				read:       readJSONMCPServer,
				rootKey:    "amp.mcpServers",
			}),
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "config-driven via Amp settings -> amp.skills.path",
			TrailerExample:  "Co-authored-by: amp[bot] <amp[bot]@users.noreply.github.com>",
		},

		agentClaudeCode: {
			DisplayName: "Claude Code",
			Skills:      skillsSymlink,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentClaudeCode,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readClaudeMCPServer,
				rootKey:   "mcpServers",
				defaults:  map[string]interface{}{"type": "stdio"},
				remote:    &remoteMCP{urlKey: "url", fields: map[string]interface{}{"type": "http"}},
			}),
			roles: roleRenderer(agentClaudeCode),
			Hooks: &hookTarget{
				agentName: agentClaudeCode,
				inspect:   inspectClaudeHook,
				patch:     patchClaudeHook,
			},
			Settings: &settingsTarget{
				format: settingsJSON,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
				Imports:  true,
			},
			doctorChecks: []doctorCheck{
				{Name: "claude plugins", Run: func(repoRoot, _ string, cfg config) checkResult {
					return checkClaudePlugins(repoRoot, cfg)
				}},
			},
			TrailerExample: "Co-authored-by: claude[bot] <claude[bot]@users.noreply.github.com>",
		},

		"codex": {
			DisplayName: "Codex",
			Skills:      skillsSymlink,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: "codex",
				inspect:   inspectCodexMCPServer,
				patch:     patchCodexMCPServer,
				remove:    removeCodexMCPServer,
				read:      readCodexMCPServer,
				remote:    &remoteMCP{urlKey: "url", codexHeaders: true},
			}),
			roles: roleRenderer("codex"),
			Hooks: &hookTarget{
				agentName: "codex",
				inspect:   inspectCodexHook,
				patch:     patchCodexHook,
			},
			Settings: &settingsTarget{
				format: settingsTOML,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			TrailerExample: "Co-Authored-By: codex[bot] <codex[bot]@users.noreply.github.com>",
		},

		"droid": {
			DisplayName: "Factory Droid",
			Skills:      skillsSymlink,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: "droid",
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
				defaults:  map[string]interface{}{"type": "stdio", "disabled": false},
			}),
			roles: roleRenderer("droid"),
			Hooks: &hookTarget{
				agentName: "droid",
				inspect:   inspectDroidHook,
				patch:     patchDroidHook,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			TrailerExample: "Co-authored-by: factory-droid[bot] <factory-droid[bot]@users.noreply.github.com>",
		},

		agentOpenCode: {
			DisplayName:      "OpenCode",
			Skills:           skillsSymlink,
			SkillsNativeRoot: readsAgentsSkillsRoot,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentOpenCode,
				inspect:   inspectOpenCodeMCPServer,
				patch:     patchOpenCodeMCPServer,
				remove:    removeJSONMCPServer,
				read:      readOpenCodeMCPServer,
				rootKey:   "mcp",
			}),
			roles:           roleRenderer(agentOpenCode),
			IntegrationNote: "skills read natively from ~/.agents/skills (mirrored into the skill root only when the config root differs)",
			doctorChecks: []doctorCheck{
				{Name: "opencode duplicate skills", Run: checkOpenCodeDuplicateSkills},
			},
		},

		agentPi: {
			DisplayName: "Pi",
			Detect:      detectVanillaPi,
			Skills:      skillsSymlink,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentPi,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
				remote:    &remoteMCP{urlKey: "url"},
			}),
			roles: roleRenderer(agentPi),
			Hooks: extensionHookTarget(agentPi),
			Settings: &settingsTarget{
				format: settingsJSON,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "MCP is built in since Pi 1.0 (older Pi needs pi-mcp-adapter); roles require pi-subagents; Agent Plugins project through managed skills and MCP",
			TrailerExample:  "Co-authored-by: pi[bot] <pi[bot]@users.noreply.github.com>",
		},

		agentOMP: {
			DisplayName: "OMP",
			Skills:      skillsSymlink,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentOMP,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
			}),
			roles: roleRenderer(agentOMP),
			Hooks: extensionHookTarget(agentOMP),
			Settings: &settingsTarget{
				format: settingsYAML,
			},
			// OMP falls back to ~/.agents/AGENTS.md; its own file wins when
			// present, so composed instructions and other config roots land here.
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
		},

		agentQwenCode: {
			DisplayName: "Qwen Code",
			Skills:      skillsConfigDriven,
			InspectSkills: func(agent agentConfig, expected map[string]string, agentsSkillRoot string, cfg config, home string) (agentReport, error) {
				return inspectQwenAgent(agent, expected, agentsSkillRoot, cfg, home)
			},
			Setup: patchQwenConfig,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentQwenCode,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
			}),
			roles: roleRenderer(agentQwenCode),
			Hooks: &hookTarget{
				agentName: agentQwenCode,
				inspect:   inspectQwenHook,
				patch:     patchQwenHook,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "config-driven via ~/.qwen/settings.json -> skills.directories",
		},

		// Devin CLI keeps its user config in ~/.config/devin
		// (https://docs.devin.ai/cli/reference/configuration/global-vs-local),
		// and the Devin Local agent in Devin Desktop uses the same files
		// (https://docs.devin.ai/desktop/devin-local/customizations).
		// No roles: custom subagents restrict tools by names the docs list
		// only in part. No hooks: Devin loads Claude Code's hooks by default.
		agentDevin: {
			DisplayName:      "Devin",
			Skills:           skillsSymlink,
			SkillsNativeRoot: readsAgentsSkillsRoot,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentDevin,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
				remote:    &remoteMCP{urlKey: "url"},
			}),
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "skills read natively from ~/.agents/skills; MCP to ~/.config/devin/mcp_config.json; roles are not rendered (Devin loads the role files in ~/.agents/agents itself when that is the config root, with their tool names as written); no hooks are written because Devin loads Claude Code's hooks by default (read_config_from.claude), as it does ~/.claude/CLAUDE.md and Claude Code's MCP servers",
		},

		agentGemini: {
			DisplayName:      "Gemini CLI",
			Skills:           skillsSymlink,
			SkillsNativeRoot: readsAgentsSkillsRoot,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentGemini,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
				remote:    &remoteMCP{urlKey: "httpUrl"},
			}),
			roles: roleRenderer(agentGemini),
			Hooks: &hookTarget{
				agentName: agentGemini,
				inspect:   inspectGeminiHook,
				patch:     patchGeminiHook,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "skills read natively from ~/.agents/skills; MCP servers and hooks go to ~/.gemini/settings.json",
		},

		agentCursor: {
			DisplayName:      "Cursor",
			Skills:           skillsSymlink,
			SkillsNativeRoot: readsAgentsSkillsRoot,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentCursor,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
				remote:    &remoteMCP{urlKey: "url", envRef: func(name string) string { return "${env:" + name + "}" }},
			}),
			roles: roleRenderer(agentCursor),
			Hooks: &hookTarget{
				agentName: agentCursor,
				inspect:   inspectCursorHook,
				patch:     patchCursorHook,
			},
			IntegrationNote: "skills read natively from ~/.agents/skills; if Cursor's third-party configs are on, Claude Code hooks also run there",
		},

		agentCopilot: {
			DisplayName:      "GitHub Copilot CLI",
			Skills:           skillsSymlink,
			SkillsNativeRoot: readsAgentsSkillsRoot,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentCopilot,
				inspect:   inspectJSONMCPServer,
				patch:     patchCopilotMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
				defaults:  map[string]interface{}{"type": "local"},
			}),
			roles: roleRenderer(agentCopilot),
			Hooks: &hookTarget{
				agentName: agentCopilot,
				inspect:   inspectCopilotHook,
				patch:     patchCopilotHook,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "skills read natively from ~/.agents/skills",
		},

		agentGrok: {
			DisplayName:      "Grok Build",
			Skills:           skillsSymlink,
			SkillsNativeRoot: readsAgentsSkillsRoot,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentGrok,
				inspect:   inspectCodexMCPServer,
				patch:     patchCodexMCPServer,
				remove:    removeCodexMCPServer,
				read:      readCodexMCPServer,
				remote:    &remoteMCP{urlKey: "url"},
			}),
			roles: roleRenderer(agentGrok),
			Hooks: &hookTarget{
				agentName: agentGrok,
				inspect:   inspectGrokHook,
				patch:     patchGrokHook,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "skills read natively from ~/.agents/skills; Grok also reads Claude Code's skills, roles, hooks and MCP and dedups them by name",
		},

		agentAgy: {
			DisplayName: "Antigravity",
			Skills:      skillsSymlink,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentAgy,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
			}),
			roles: roleRenderer(agentAgy),
			Hooks: &hookTarget{
				agentName: agentAgy,
				inspect:   inspectAgyHook,
				patch:     patchAgyHook,
			},
			Settings: &settingsTarget{
				format: settingsJSON,
			},
			RootInstructions: &rootInstructionsCapability{
				Expected:      func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
				NoSetupImport: true,
			},
			IntegrationNote: "skills go to ~/.gemini/config/skills, roles to ~/.gemini/config/agents/<name>.md, MCP to ~/.gemini/config/mcp_config.json, hooks to ~/.gemini/config/hooks.json, and CLI settings to ~/.gemini/antigravity-cli/settings.json; root file ~/.gemini/GEMINI.md is shared with Gemini CLI",
			doctorChecks: []doctorCheck{
				{Name: "agy duplicate skills", Run: checkAgyDuplicateSkills},
				{Name: "agy legacy agents", Run: checkAgyLegacyAgents},
				{Name: "agy rule size", Run: checkAgyRuleSize},
			},
		},

		agentKimi: {
			DisplayName:      "Kimi Code",
			Skills:           skillsSymlink,
			SkillsNativeRoot: readsAgentsSkillsRoot,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentKimi,
				inspect:   inspectJSONMCPServer,
				patch:     patchJSONMCPServer,
				remove:    removeJSONMCPServer,
				read:      readJSONMCPServer,
				rootKey:   "mcpServers",
			}),
			roles: roleRenderer(agentKimi),
			Hooks: &hookTarget{
				agentName: agentKimi,
				inspect:   inspectKimiHook,
				patch:     patchKimiHook,
			},
			IntegrationNote: "skills, agents and AGENTS.md are read natively from ~/.agents; MCP goes to ~/.kimi-code/mcp.json and hooks to [[hooks]] in ~/.kimi-code/config.toml ($KIMI_CODE_HOME moves both)",
		},

		agentDSH: {
			DisplayName:      "DeepSeek Harness",
			Skills:           skillsSymlink,
			SkillsNativeRoot: dshReadsAgentsSkills,
			MCP: mcpTargetPtr(mcpTarget{
				agentName: agentDSH,
				inspect:   inspectDSHMCPServer,
				patch:     patchDSHMCPServer,
				remove:    removeDSHMCPServer,
				read:      readDSHMCPServer,
			}),
			RootInstructions: &rootInstructionsCapability{
				Expected: func(repoRoot string) string { return filepath.Join(repoRoot, "AGENTS.md") },
			},
			IntegrationNote: "skills read natively from ~/.agents/skills; MCP goes to tackroom-mcp-* rows in ~/.dsh/cordis.patch.yml (every profile)",
		},

		agentOuroboros: {
			DisplayName:   "Ouroboros",
			DetectHome:    detectOuroboros,
			Skills:        skillsConfigDriven,
			InspectSkills: inspectOuroborosAgent,
			Setup:         patchOuroborosSkillsFolder,
			MCP: mcpTargetPtr(mcpTarget{
				agentName:  agentOuroboros,
				inspect:    inspectOuroborosMCPServer,
				patch:      patchOuroborosMCPServer,
				remove:     removeOuroborosMCPServer,
				read:       readOuroborosMCPServer,
				literalEnv: true,
			}),
			ApplyRoles: applyOuroborosRoles,
			doctorChecks: []doctorCheck{
				{Name: "ouroboros settings", Run: checkOuroborosSettings},
			},
			IntegrationNote: "everything goes to ~/Ouroboros/data/settings.json under its lock: skills via My folder (set only when empty), stdio MCP servers to MCP_SERVERS (${VAR} env is skipped), roles to tackroom.* rows of OUROBOROS_SUBAGENTS (one agent_session row per engine; role instructions are not carried). Owner rules and My folder trust are written only by `tackroom sync --ouroboros-rules --yes`",
		},
	}
}

func roleRenderer(name string) agentrole.Renderer {
	renderer, ok := agentrole.Lookup(name)
	if !ok {
		panic("missing role renderer for " + name)
	}
	return renderer
}

func getHarnesses() map[string]*harness {
	harnessesOnce.Do(initHarnesses)
	return harnesses
}

func mcpTargetPtr(t mcpTarget) *mcpTarget {
	return &t
}

// harnessFor returns the harness an agent entry configures.
// Returns nil if no harness is registered (unknown agent).
func harnessFor(agent agentConfig) *harness {
	return getHarnesses()[agent.harnessName()]
}

// harnessDisplayName returns the human-facing product name for an agent entry,
// falling back to the config key for harnesses without one registered. An
// entry with a name of its own keeps it, so two targets can be told apart.
func harnessDisplayName(agent agentConfig) string {
	h := harnessFor(agent)
	if h == nil || h.DisplayName == "" {
		return agent.Name
	}
	if normalizeAgentName(agent.Name) != agent.harnessName() {
		return h.DisplayName + " (" + agent.Name + ")"
	}
	return h.DisplayName
}

// integrationNote is the harness's note, naming the agent's own folder when
// config_dir moves it.
func integrationNote(agent agentConfig, home string) string {
	h := harnessFor(agent)
	if h == nil {
		return ""
	}
	if agent.moved(home) {
		return strings.ReplaceAll(h.IntegrationNote, defaultHarnessPaths[agent.harnessName()].Dir+"/", displayPath(agent.paths(home).Dir, home)+"/")
	}
	return h.IntegrationNote
}

// mcpTargetForHarness returns the MCP target from the harness registry, aimed
// at the agent's own config file.
func mcpTargetForHarness(agent agentConfig) (mcpTarget, error) {
	h := harnessFor(agent)
	if h == nil || h.MCP == nil {
		return mcpTarget{}, fmt.Errorf("agent %q has no MCP support", agent.Name)
	}
	target := *h.MCP
	if target.configPath == nil {
		target.configPath = func(home string) string { return agent.paths(home).MCP }
	}
	return target, nil
}

// hookTargetForHarness returns the hook target from the harness registry.
func hookTargetForHarness(agent agentConfig) (hookTarget, bool) {
	h := harnessFor(agent)
	if h == nil || h.Hooks == nil {
		return hookTarget{}, false
	}
	return *h.Hooks, true
}

// hasMCPSupport returns true if the agent has MCP support registered.
// hasRemoteMCPSupport reports whether tackroom renders remote (url) MCP
// servers for the agent. Others skip them until someone asks.
func hasRemoteMCPSupport(agent agentConfig) bool {
	target, err := mcpTargetForHarness(agent)
	return err == nil && target.remote != nil
}

func hasMCPSupport(agent agentConfig) bool {
	h := harnessFor(agent)
	return h != nil && h.MCP != nil
}

// allHarnessNames returns all registered agent names.
func allHarnessNames() []string {
	names := make([]string, 0, len(getHarnesses()))
	for name := range getHarnesses() {
		names = append(names, name)
	}
	return names
}

// sortedHarnessNames returns all registered agent names in alphabetical order.
func sortedHarnessNames() []string {
	names := allHarnessNames()
	sort.Strings(names)
	return names
}

func detectVanillaPi(executable string) bool {
	// executable is the absolute path returned by exec.LookPath in isDetected.
	version, _ := exec.Command(executable, "--version").CombinedOutput() // nosemgrep: go.lang.security.audit.dangerous-exec-command
	return !bytes.HasPrefix(bytes.TrimSpace(version), []byte("omp/"))
}
