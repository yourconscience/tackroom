package app

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/yourconscience/tackroom/internal/agentrole"
)

func loadContext(opts runOptions) (string, string, config, []agentConfig, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", config{}, nil, fmt.Errorf("resolve home: %w", err)
	}

	configPath, err := resolveConfigPath(opts.ConfigPath, home)
	if err != nil {
		return "", "", config{}, nil, err
	}
	repoRoot := filepath.Dir(configPath)
	if err := checkConfigRoot(repoRoot); err != nil {
		return "", "", config{}, nil, err
	}

	var cfg config
	if opts.ConfigOverride != nil {
		cfg = *opts.ConfigOverride
	} else {
		cfg, err = loadConfig(repoRoot, home, configPath)
		if err != nil {
			return "", "", config{}, nil, err
		}
	}

	selected, err := selectAgents(cfg, opts.Agents)
	if err != nil {
		return "", "", config{}, nil, err
	}

	return repoRoot, home, cfg, selected, nil
}
func loadConfig(repoRoot string, home string, overridePath string) (config, error) {
	configPath := overridePath
	if strings.TrimSpace(configPath) == "" {
		configPath = defaultConfigPath(repoRoot)
	}
	doc, err := newConfigDocument(configPath, home)
	if err != nil {
		return config{}, err
	}
	return doc.effective, nil
}

func mergeConfig(base *config, overlay config) {
	// An overlay entry replaces the shared one, but stays the same target: it
	// keeps the harness and folder it does not name.
	agents := append([]agentConfig(nil), overlay.Agents...)
	for i := range agents {
		shared := base.agent(agents[i].Name)
		if agents[i].Harness == "" {
			agents[i].Harness = shared.Harness
		}
		if agents[i].ConfigDir == "" {
			agents[i].ConfigDir = shared.ConfigDir
		}
	}
	base.Agents = mergeByKey(base.Agents, agents, func(a agentConfig) string { return normalizeAgentName(a.Name) })
	base.ExternalSkills = mergeByKey(base.ExternalSkills, overlay.ExternalSkills, sourceName)
	base.MCPServers = mergeByKey(base.MCPServers, overlay.MCPServers, func(s mcpServerConfig) string { return strings.TrimSpace(s.Name) })
	base.Hooks = mergeByKey(base.Hooks, overlay.Hooks, func(h hookConfig) string { return strings.TrimSpace(h.Name) })
	base.PublishTargets = mergeByKey(base.PublishTargets, overlay.PublishTargets, func(t publishTarget) string { return strings.TrimSpace(t.Name) })
	if overlay.ContextNoteTokens != nil {
		base.ContextNoteTokens = overlay.ContextNoteTokens
	}
	if overlay.PeriodicSync != nil {
		base.PeriodicSync = overlay.PeriodicSync
	}
	if strings.TrimSpace(overlay.RolePreset) != "" {
		base.RolePreset = overlay.RolePreset
	}
	if overlay.Instructions != nil {
		base.Instructions = append([]string(nil), overlay.Instructions...)
	}
	if overlay.TrustedPackages != nil {
		trusted := append([]string(nil), *overlay.TrustedPackages...)
		base.TrustedPackages = &trusted
	}
	if overlay.UI != nil {
		// Each ui key the local file sets replaces the shared one, so a
		// machine can change ui.view without repeating ui.links.
		merged := uiConfig{}
		if base.UI != nil {
			merged = *base.UI
		}
		if overlay.UI.Links != nil {
			merged.Links = append([]uiLink(nil), overlay.UI.Links...)
		}
		if o := overlay.UI.View; o != nil {
			view := uiViewConfig{}
			if merged.View != nil {
				view = *merged.View
			}
			if o.Addr != "" {
				view.Addr = o.Addr
			}
			if o.IdleTimeout != "" {
				view.IdleTimeout = o.IdleTimeout
			}
			if o.OpenBrowser != nil {
				openBrowser := *o.OpenBrowser
				view.OpenBrowser = &openBrowser
			}
			merged.View = &view
		}
		base.UI = &merged
	}
}

func mergeByKey[T any](base []T, overlay []T, key func(T) string) []T {
	if len(overlay) == 0 {
		return base
	}
	index := make(map[string]int, len(base))
	for i, item := range base {
		index[key(item)] = i
	}
	for _, item := range overlay {
		if i, ok := index[key(item)]; ok {
			base[i] = item
		} else {
			base = append(base, item)
		}
	}
	return base
}

// applyGlobalRolePreset fills empty per-agent RolePreset entries from the
// merged global RolePreset. Call only on the effective config after layer merge
// so shared/local files never persist inherited values.
func applyGlobalRolePreset(cfg *config) {
	global := agentrole.NormalizePreset(cfg.RolePreset)
	if global == "" {
		return
	}
	for i := range cfg.Agents {
		if strings.TrimSpace(cfg.Agents[i].RolePreset) == "" {
			cfg.Agents[i].RolePreset = global
		}
	}
}

func defaultConfigPath(repoRoot string) string {
	return filepath.Join(repoRoot, "tackroom.yaml")
}

func validateConfig(cfg *config, home string, expand bool) error {
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	dropRemovedAgents(cfg)
	cfg.RolePreset = agentrole.NormalizePreset(cfg.RolePreset)
	if cfg.RolePreset != "" && !agentrole.IsValidPreset(cfg.RolePreset) {
		return fmt.Errorf("config role_preset %q is unknown (valid: %s)", cfg.RolePreset, strings.Join(agentrole.PresetNames(), ", "))
	}

	seen := make(map[string]struct{})
	for i := range cfg.Agents {
		cfg.Agents[i].Name = normalizeAgentName(cfg.Agents[i].Name)
		if err := validateAgentHarness(cfg, i, home, expand); err != nil {
			return err
		}
		if expand {
			cfg.Agents[i] = cfg.settled(cfg.Agents[i], home)
		}
		if cfg.Agents[i].Name == "" {
			return errors.New("config agent name cannot be empty")
		}
		if cfg.Agents[i].SkillRoot == "" && cfg.Agents[i].ConfigDir == "" && (!cfg.isOverlay || expand) {
			return fmt.Errorf("config agent %s is missing skill_root", cfg.Agents[i].Name)
		}
		if _, ok := seen[cfg.Agents[i].Name]; ok {
			return fmt.Errorf("config agent %s is duplicated", cfg.Agents[i].Name)
		}
		seen[cfg.Agents[i].Name] = struct{}{}

		if cfg.Agents[i].Packages != nil {
			packages := *cfg.Agents[i].Packages
			seenPackages := make(map[string]struct{}, len(packages))
			for j, pkg := range packages {
				pkg = strings.TrimSpace(pkg)
				if pkg == "" {
					return fmt.Errorf("config agent %s has an empty package", cfg.Agents[i].Name)
				}
				if _, ok := seenPackages[pkg]; ok {
					return fmt.Errorf("config agent %s has duplicate package %q", cfg.Agents[i].Name, pkg)
				}
				seenPackages[pkg] = struct{}{}
				packages[j] = pkg
			}
			cfg.Agents[i].Packages = &packages
			if cfg.Agents[i].harnessName() != agentPi && (expand || !cfg.isOverlay || harnessFor(cfg.Agents[i]) != nil) {
				return fmt.Errorf("config agent %s does not support packages", cfg.Agents[i].Name)
			}
		}

		if cfg.Agents[i].Settings != nil {
			if err := validateAgentSettings(cfg.Agents[i]); err != nil {
				return err
			}
		}
		cfg.Agents[i].RolePreset = agentrole.NormalizePreset(cfg.Agents[i].RolePreset)
		if cfg.Agents[i].RolePreset != "" && !agentrole.IsValidPreset(cfg.Agents[i].RolePreset) {
			return fmt.Errorf("config agent %s role_preset %q is unknown (valid: %s)", cfg.Agents[i].Name, cfg.Agents[i].RolePreset, strings.Join(agentrole.PresetNames(), ", "))
		}
	}

	// keepMCPTarget settles one name of an MCP agents list. The local overlay,
	// or a file without agents, cannot tell which harness a name is of when the
	// other file says so: it keeps the name, and the merged config (expand)
	// drops it with a warning if it still has no MCP support.
	keepMCPTarget := func(name string) (keep bool, known bool) {
		agent := cfg.agent(name)
		_, known = seen[name]
		known = known || len(seen) == 0
		unregistered := harnessFor(agent) == nil
		if unregistered && !expand && (cfg.isOverlay || len(seen) == 0) {
			return true, known
		}
		return hasMCPSupport(agent), known || (unregistered && expand)
	}

	seenExt := make(map[string]struct{})
	for i := range cfg.ExternalSkills {
		src := &cfg.ExternalSkills[i]
		src.URL = strings.TrimSpace(src.URL)
		if src.URL == "" {
			return errors.New("config external_skills entry has empty url")
		}
		src.Branch = strings.TrimSpace(src.Branch)
		if src.Branch == "" {
			src.Branch = "main"
		}
		src.SkillDir = strings.TrimSpace(src.SkillDir)
		if src.SkillDir != "" && len(src.SkillDirs) > 0 {
			return fmt.Errorf("config external_skills repo %q cannot set both skill_dir and skill_dirs", sourceName(*src))
		}
		if src.SkillDir == "" && len(src.SkillDirs) == 0 {
			src.SkillDir = "skills"
		}
		seenDirs := make(map[string]struct{})
		if src.SkillDir != "" {
			clean, err := cleanExternalSkillDir(src.SkillDir)
			if err != nil {
				return fmt.Errorf("config external_skills repo %q: %w", sourceName(*src), err)
			}
			src.SkillDir = clean
		}
		for j := range src.SkillDirs {
			clean, err := cleanExternalSkillDir(src.SkillDirs[j])
			if err != nil {
				return fmt.Errorf("config external_skills repo %q: %w", sourceName(*src), err)
			}
			if _, exists := seenDirs[clean]; exists {
				return fmt.Errorf("config external_skills repo %q has duplicate skill_dirs path %q", sourceName(*src), clean)
			}
			seenDirs[clean] = struct{}{}
			src.SkillDirs[j] = clean
		}
		src.Name = strings.TrimSpace(src.Name)
		name := sourceName(*src)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return fmt.Errorf("config external_skills: cannot derive safe repo name from %q", src.URL)
		}
		// Names are cache directories; compare them the way a
		// case-insensitive filesystem would.
		if _, ok := seenExt[strings.ToLower(name)]; ok {
			return fmt.Errorf("config external_skills repo %q is duplicated; set a distinct `name:` on one of them", name)
		}
		seenExt[strings.ToLower(name)] = struct{}{}
		for j, agentName := range src.ExcludeAgents {
			agentName = normalizeAgentName(agentName)
			if _, ok := seen[agentName]; len(seen) > 0 && !ok {
				return fmt.Errorf("config external_skills repo %q exclude_agents names unknown agent %q", name, agentName)
			}
			src.ExcludeAgents[j] = agentName
		}

		if src.MCP && len(src.MCPAgents) > 0 {
			kept := src.MCPAgents[:0]
			for _, agentName := range src.MCPAgents {
				agentName = normalizeAgentName(agentName)
				if agentName == "" {
					continue
				}
				keep, known := keepMCPTarget(agentName)
				if !known {
					return fmt.Errorf("config external_skills repo %q mcp_agents targets unknown agent %q", name, agentName)
				}
				if !keep {
					fmt.Fprintf(os.Stderr, "warning: config external_skills repo %q mcp_agents targets agent %q without MCP support; target ignored\n", name, agentName)
					continue
				}
				kept = append(kept, agentName)
			}
			src.MCPAgents = kept
		}
	}

	seenMCP := make(map[string]struct{})
	for i := range cfg.MCPServers {
		cfg.MCPServers[i].Name = strings.TrimSpace(cfg.MCPServers[i].Name)
		if cfg.MCPServers[i].Name == "" {
			return errors.New("config MCP server name cannot be empty")
		}
		if err := validateMCPTransport(cfg.MCPServers[i]); err != nil {
			return err
		}
		// Fail before sync writes anything, not halfway through the agents. A
		// server that is off is written nowhere, so its headers are not checked.
		if server := cfg.MCPServers[i]; server.Enabled && server.URL != "" && mcpServerTargetsHarness(*cfg, server, agentCodex) {
			if _, err := splitCodexHeaders(server.Headers); err != nil {
				return fmt.Errorf("config MCP server %s: %w, or leave codex out of its agents list", server.Name, err)
			}
		}
		if _, ok := seenMCP[cfg.MCPServers[i].Name]; ok {
			return fmt.Errorf("config MCP server %s is duplicated", cfg.MCPServers[i].Name)
		}
		seenMCP[cfg.MCPServers[i].Name] = struct{}{}
		kept := cfg.MCPServers[i].Agents[:0]
		for j := range cfg.MCPServers[i].Agents {
			agentName := normalizeAgentName(cfg.MCPServers[i].Agents[j])
			keep, known := keepMCPTarget(agentName)
			if !known {
				return fmt.Errorf("config MCP server %s targets unknown agent %q", cfg.MCPServers[i].Name, agentName)
			}
			// Legacy configs predate the Pi/OMP split and target "pi" with MCP.
			// Dropping the target with a warning keeps setup/status/doctor usable
			// on old configs instead of hard-failing on first contact.
			if !keep {
				hint := ""
				if agentName == agentPi {
					hint = ` (if this config predates the Pi/OMP split, rename "pi" to "omp" in tackroom.yaml)`
				}
				fmt.Fprintf(os.Stderr, "warning: config MCP server %s targets agent %q without MCP support; target ignored%s\n", cfg.MCPServers[i].Name, agentName, hint)
				continue
			}
			kept = append(kept, agentName)
		}
		cfg.MCPServers[i].Agents = kept
	}

	seenHooks := make(map[string]struct{})
	for i := range cfg.Hooks {
		cfg.Hooks[i].Name = strings.TrimSpace(cfg.Hooks[i].Name)
		cfg.Hooks[i].Event = strings.TrimSpace(cfg.Hooks[i].Event)
		cfg.Hooks[i].Command = strings.TrimSpace(cfg.Hooks[i].Command)
		if cfg.Hooks[i].Name == "" {
			return errors.New("config hook name cannot be empty")
		}
		if cfg.Hooks[i].Event == "" {
			return fmt.Errorf("config hook %s is missing event", cfg.Hooks[i].Name)
		}
		if cfg.Hooks[i].Command == "" {
			return fmt.Errorf("config hook %s is missing command", cfg.Hooks[i].Name)
		}
		if cfg.Hooks[i].Timeout < 0 {
			return fmt.Errorf("config hook %s has negative timeout", cfg.Hooks[i].Name)
		}
		if _, ok := seenHooks[cfg.Hooks[i].Name]; ok {
			return fmt.Errorf("config hook %s is duplicated", cfg.Hooks[i].Name)
		}
		seenHooks[cfg.Hooks[i].Name] = struct{}{}
		for j := range cfg.Hooks[i].Agents {
			cfg.Hooks[i].Agents[j] = normalizeAgentName(cfg.Hooks[i].Agents[j])
			agentName := cfg.Hooks[i].Agents[j]
			if len(seen) > 0 {
				if _, ok := seen[agentName]; !ok {
					return fmt.Errorf("config hook %s targets unknown agent %q", cfg.Hooks[i].Name, agentName)
				}
			}
		}
	}

	if cfg.UI != nil {
		seenLinks := make(map[string]struct{}, len(cfg.UI.Links))
		for i := range cfg.UI.Links {
			link := &cfg.UI.Links[i]
			link.Name = strings.TrimSpace(link.Name)
			link.URL = strings.TrimSpace(link.URL)
			if link.Name == "" {
				return errors.New("config ui link name cannot be empty")
			}
			if _, ok := seenLinks[link.Name]; ok {
				return fmt.Errorf("config ui link %s is duplicated", link.Name)
			}
			seenLinks[link.Name] = struct{}{}
			if strings.HasPrefix(link.URL, "/") && !strings.HasPrefix(link.URL, "//") {
				continue
			}
			parsed, err := url.Parse(link.URL)
			if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
				return fmt.Errorf("config ui link %s must be an absolute https URL or origin-relative path", link.Name)
			}
		}
		if view := cfg.UI.View; view != nil {
			view.Addr = strings.TrimSpace(view.Addr)
			view.IdleTimeout = strings.TrimSpace(view.IdleTimeout)
			if view.Addr != "" {
				if err := validateLoopbackAddr(view.Addr); err != nil {
					return fmt.Errorf("config ui.view.addr: %w", err)
				}
			}
			if view.IdleTimeout != "" {
				if _, err := parseViewIdleTimeout(view.IdleTimeout); err != nil {
					return fmt.Errorf("config ui.view.idle_timeout: %w", err)
				}
			}
		}
	}

	seenPub := make(map[string]struct{})
	for i := range cfg.PublishTargets {
		t := &cfg.PublishTargets[i]
		t.Name = strings.TrimSpace(t.Name)
		t.Kind = strings.TrimSpace(t.Kind)
		t.VersionStrategy = strings.TrimSpace(t.VersionStrategy)
		t.APIKeyEnv = strings.TrimSpace(t.APIKeyEnv)
		if t.Name == "" {
			return errors.New("config publish target name cannot be empty")
		}
		if _, ok := seenPub[t.Name]; ok {
			return fmt.Errorf("config publish target %s is duplicated", t.Name)
		}
		seenPub[t.Name] = struct{}{}
		if t.Kind == "" {
			t.Kind = publishKindOpenAISkills
		}
		if t.Kind != publishKindOpenAISkills {
			return fmt.Errorf("config publish target %s has unsupported kind %q (only %q)", t.Name, t.Kind, publishKindOpenAISkills)
		}
		if t.VersionStrategy == "" {
			t.VersionStrategy = publishStrategyNewVersion
		}
		if t.VersionStrategy != publishStrategyNewVersion && t.VersionStrategy != publishStrategySetDefault {
			return fmt.Errorf("config publish target %s has unsupported version_strategy %q (%q or %q)", t.Name, t.VersionStrategy, publishStrategyNewVersion, publishStrategySetDefault)
		}
		if t.APIKeyEnv == "" {
			t.APIKeyEnv = publishDefaultAPIKeyEnv
		}
		seenSkills := make(map[string]struct{}, len(t.Skills))
		for j := range t.Skills {
			t.Skills[j] = strings.TrimSpace(t.Skills[j])
			if t.Skills[j] == "" {
				continue
			}
			if _, ok := seenSkills[t.Skills[j]]; ok {
				return fmt.Errorf("config publish target %s lists skill %q more than once", t.Name, t.Skills[j])
			}
			seenSkills[t.Skills[j]] = struct{}{}
		}
	}

	seenInstructions := make(map[string]struct{}, len(cfg.Instructions))
	for i := range cfg.Instructions {
		cfg.Instructions[i] = strings.TrimSpace(cfg.Instructions[i])
		if cfg.Instructions[i] == "" {
			return errors.New("config instructions has an empty path")
		}
		path := filepath.Clean(cfg.Instructions[i])
		if path == "AGENTS.md" {
			return errors.New("config instructions must not list AGENTS.md; it is always first")
		}
		if _, ok := seenInstructions[path]; ok {
			return fmt.Errorf("config instructions lists %q more than once", path)
		}
		seenInstructions[path] = struct{}{}
	}

	if cfg.TrustedPackages != nil {
		trusted := *cfg.TrustedPackages
		for i := range trusted {
			trusted[i] = strings.TrimSpace(trusted[i])
			if !validTrustedPackage(trusted[i]) {
				return fmt.Errorf("config trusted_packages entry %q must be npm:<name> or pypi:<name>", trusted[i])
			}
		}
	}

	return nil
}

func selectAgents(cfg config, override string) ([]agentConfig, error) {
	index := make(map[string]agentConfig, len(cfg.Agents))
	for _, agent := range cfg.Agents {
		index[agent.Name] = agent
	}

	if strings.TrimSpace(override) == "" {
		var selected []agentConfig
		for _, agent := range cfg.Agents {
			if agent.Enabled {
				selected = append(selected, agent)
			}
		}
		if len(selected) == 0 {
			return nil, errors.New("config has no enabled agents; use --agents to override")
		}
		return selected, nil
	}

	var selected []agentConfig
	seen := make(map[string]struct{})
	for _, part := range strings.Split(override, ",") {
		name := normalizeAgentName(part)
		if name == "" {
			continue
		}
		agent, ok := index[name]
		if !ok {
			return nil, fmt.Errorf("unknown agent %q in --agents", name)
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		selected = append(selected, agent)
	}
	if len(selected) == 0 {
		return nil, errors.New("--agents did not resolve to any configured agents")
	}
	return selected, nil
}

func findRoots() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("resolve home: %w", err)
	}
	configPath, err := resolveConfigPath("", home)
	if err != nil {
		return "", "", err
	}
	root := filepath.Dir(configPath)
	return root, filepath.Join(root, "skills", "tackroom"), nil
}

func resolveConfigPath(overridePath string, home string) (string, error) {
	path := strings.TrimSpace(overridePath)
	if path != "" {
		return absoluteExpandedPath(path, home)
	}
	if env := strings.TrimSpace(os.Getenv("TACKROOM_HOME")); env != "" {
		root, err := absoluteExpandedPath(env, home)
		if err != nil {
			return "", err
		}
		return filepath.Join(root, "tackroom.yaml"), nil
	}
	root := filepath.Join(home, ".agents")
	return filepath.Join(root, "tackroom.yaml"), nil
}

func absoluteExpandedPath(path string, home string) (string, error) {
	expanded := expandPath(path, home)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	return abs, nil
}

// refuseWorktreeRoot rejects repo roots that are (or live under) a linked
// git worktree. sync materializes absolute links into the repo root; when
// the worktree is removed those links dangle and every managed skill
// breaks (ENOENT). The canonical checkout is the only valid root.
//
// Two detections: a linked worktree has a .git FILE pointing at its git
// dir (the canonical checkout has a .git directory or none), and the
// project convention places worktrees under .worktrees/, which catches
// roots whose .git check cannot run (missing dir, odd layouts).
// checkConfigRoot runs every guard a config root must pass before use.
func checkConfigRoot(repoRoot string) error {
	if err := refuseWorktreeRoot(repoRoot); err != nil {
		return err
	}
	return refuseLegacyRoot(repoRoot)
}

// legacyRootFiles maps files written before the rename from dotagents to
// their tackroom names.
var legacyRootFiles = [][2]string{
	{"dotagents.yaml", "tackroom.yaml"},
	{"dotagents.local.yaml", "tackroom.local.yaml"},
	{".dotagents-starter.json", ".tackroom-starter.json"},
}

// refuseLegacyRoot stops when a config root still holds pre-rename files
// without their tackroom counterparts. Running anyway would start a parallel
// config or silently drop machine-local overrides.
func refuseLegacyRoot(repoRoot string) error {
	var missing []string
	for _, pair := range legacyRootFiles {
		if hasFile(filepath.Join(repoRoot, pair[0])) && !hasFile(filepath.Join(repoRoot, pair[1])) {
			missing = append(missing, fmt.Sprintf("mv %s %s", pair[0], pair[1]))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("config root %s still uses dotagents file names; rename them first (see docs/upgrading.md):\n  %s", repoRoot, strings.Join(missing, "\n  "))
}

func refuseWorktreeRoot(repoRoot string) error {
	resolved := repoRoot
	if real, err := filepath.EvalSymlinks(repoRoot); err == nil {
		resolved = real
	}
	refuse := func() error {
		return fmt.Errorf("refusing to run with repo root %s: it is (or lives inside) a linked git worktree; materialized links would dangle when the worktree is removed — run from the canonical checkout", repoRoot)
	}
	if fi, err := os.Stat(filepath.Join(resolved, ".git")); err == nil && fi.Mode().IsRegular() {
		return refuse()
	}
	for _, seg := range strings.Split(filepath.ToSlash(resolved), "/") {
		if seg == ".worktrees" {
			return refuse()
		}
	}
	return nil
}

func expandPath(path string, home string) string {
	path = strings.TrimSpace(path)
	switch {
	case path == "~":
		return home
	case strings.HasPrefix(path, "~/.kimi-code/") && strings.TrimSpace(os.Getenv("KIMI_CODE_HOME")) != "":
		// Kimi Code moves its skills and agents directories with $KIMI_CODE_HOME.
		return filepath.Join(harnessDir(agentKimi, home), strings.TrimPrefix(path, "~/.kimi-code/"))
	case strings.HasPrefix(path, "~/"):
		return filepath.Join(home, strings.TrimPrefix(path, "~/"))
	default:
		return path
	}
}

// legacyAgentNames maps former and alternate harness names to their current
// ones, so older configs and CLI arguments keep working.
var legacyAgentNames = map[string]string{
	"claude-code": agentClaudeCode,
	"qwen":        agentQwenCode,
}

// removedAgentGemini is the key of Gemini CLI, whose support was removed. It
// is not an alias for agy: Antigravity CLI reads other files.
const removedAgentGemini = "gemini"

var removedAgentWarning sync.Once

// dropRemovedAgents lets a config that still names gemini load: the agent
// entry and every agents list item naming it are ignored, with one warning.
// A server, hook or source MCP whose list named only gemini is turned off, so
// the emptied list does not widen it to every harness.
func dropRemovedAgents(cfg *config) {
	dropped := false
	without := func(names []string) ([]string, bool) {
		isGemini := func(name string) bool { return normalizeAgentName(name) == removedAgentGemini }
		if !slices.ContainsFunc(names, isGemini) {
			return names, false
		}
		dropped = true
		// A new slice: another copy of the config may share this one's array.
		kept := make([]string, 0, len(names))
		for _, name := range names {
			if !isGemini(name) {
				kept = append(kept, name)
			}
		}
		return kept, len(kept) == 0
	}
	// A new slice: another copy of the config may share this one's array.
	agents := make([]agentConfig, 0, len(cfg.Agents))
	for _, agent := range cfg.Agents {
		if normalizeAgentName(agent.Name) == removedAgentGemini {
			dropped = true
			continue
		}
		agents = append(agents, agent)
	}
	cfg.Agents = agents
	for i := range cfg.MCPServers {
		var emptied bool
		if cfg.MCPServers[i].Agents, emptied = without(cfg.MCPServers[i].Agents); emptied {
			cfg.MCPServers[i].Enabled = false
		}
	}
	for i := range cfg.Hooks {
		var emptied bool
		if cfg.Hooks[i].Agents, emptied = without(cfg.Hooks[i].Agents); emptied {
			cfg.Hooks[i].Enabled = false
		}
	}
	for i := range cfg.ExternalSkills {
		src := &cfg.ExternalSkills[i]
		src.ExcludeAgents, _ = without(src.ExcludeAgents)
		var emptied bool
		if src.MCPAgents, emptied = without(src.MCPAgents); emptied {
			src.MCP = false
		}
	}
	if dropped {
		removedAgentWarning.Do(func() {
			fmt.Fprintln(os.Stderr, `warning: tackroom no longer supports Gemini CLI; the "gemini" agent and every agents list item naming it are ignored. Use "agy" (Antigravity CLI) instead.`)
		})
	}
}

// mcpServerTargetsHarness reports whether a server is meant for an agent of
// this harness: named in its agents list, or the list is empty and the agent is
// enabled.
func mcpServerTargetsHarness(cfg config, server mcpServerConfig, harness string) bool {
	if len(server.Agents) > 0 {
		for _, name := range server.Agents {
			if cfg.agent(name).harnessName() == harness {
				return true
			}
		}
		return false
	}
	for _, configured := range cfg.agentsOf(harness) {
		if configured.Enabled {
			return true
		}
	}
	return false
}

// validateMCPTransport requires exactly one of command (stdio) or url
// (streamable HTTP), with only the fields that transport uses.
func validateMCPTransport(server mcpServerConfig) error {
	command := strings.TrimSpace(server.Command)
	url := strings.TrimSpace(server.URL)
	switch {
	case command == "" && url == "":
		return fmt.Errorf("config MCP server %s needs a command (stdio) or a url (remote)", server.Name)
	case command != "" && url != "":
		return fmt.Errorf("config MCP server %s sets both command and url; keep one", server.Name)
	case url != "" && !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://"):
		return fmt.Errorf("config MCP server %s url must start with http:// or https://", server.Name)
	case url != "" && (len(server.Args) > 0 || len(server.Env) > 0):
		return fmt.Errorf("config MCP server %s: args and env are for stdio servers; a remote server takes headers", server.Name)
	case command != "" && len(server.Headers) > 0:
		return fmt.Errorf("config MCP server %s: headers are for remote (url) servers", server.Name)
	}
	return nil
}

func normalizeAgentName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if current, ok := legacyAgentNames[name]; ok {
		return current
	}
	return name
}

// validateAgentSettings checks a per-harness `settings:` block: keys must be
// non-empty dotted paths, none may collide with a key tackroom already manages,
// and no literal secret may be declared where an ${ENV_VAR} reference is
// required. A harness without settings support is not an error here; sync
// reports the block as unsupported and ignores it.
func validateAgentSettings(agent agentConfig) error {
	if len(agent.Settings) == 0 {
		return fmt.Errorf("config agent %s has an empty settings block", agent.Name)
	}
	for key := range agent.Settings {
		if strings.TrimSpace(key) == "" || strings.HasPrefix(key, ".") || strings.HasSuffix(key, ".") || strings.Contains(key, "..") {
			return fmt.Errorf("config agent %s has an empty settings key %q", agent.Name, key)
		}
	}
	for _, reserved := range settingsManagedKeys[agent.harnessName()] {
		for key := range agent.Settings {
			if key == reserved || strings.HasPrefix(key, reserved+".") || strings.HasPrefix(reserved, key+".") {
				return fmt.Errorf("config agent %s settings key %q is managed by tackroom via another surface (%s)", agent.Name, key, reserved)
			}
		}
	}
	if err := validateSettingsSecrets(agent.Settings); err != nil {
		return fmt.Errorf("config agent %s: %w", agent.Name, err)
	}
	return nil
}
