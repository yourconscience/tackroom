package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Claude Code installs a plugin from a directory marketplace with its own CLI.
// An external source with `plugin: true` is installed that way from its pinned
// checkout under <config-root>/external, so Claude Code gets all the plugin
// carries (subagents too), not only its skills, and tackroom skips the
// source's skill links there. The marketplace is tackroom-owned,
// external/.claude-plugin/marketplace.json; Claude Code reads each plugin in
// place from the checkout, so a moved pin is live at its next session.
//
// Antigravity installs the same checkout with `agy plugin install <dir>` and
// copies it into ~/.gemini/config/plugins/<name>, so a moved pin is installed
// again. It has no marketplace that marks what tackroom installed, so a
// machine-local record keeps each installed plugin and its commit.
// Tested with Claude Code 2.1.347 and agy 1.5.30.

const claudeExternalMarketplace = "tackroom-external"

// nativePlugin is one external source installed as a plugin in a harness.
type nativePlugin struct {
	Name   string // the plugin's name in the harness
	Source string // external source name: its checkout under external/
}

// nativePluginManifests lists, per harness, where its CLI reads a plugin's
// name, in the order it looks. Antigravity also converts a Claude Code plugin.
var nativePluginManifests = map[string][]string{
	agentClaudeCode: {".claude-plugin/plugin.json"},
	agentAgy:        {"plugin.json", ".antigravity-plugin/plugin.json", ".gemini-plugin/plugin.json", ".claude-plugin/plugin.json"},
}

func claudeExternalMarketplacePath(home string) string {
	return filepath.Join(externalCacheDir(home), ".claude-plugin", "marketplace.json")
}

func agyPluginDir(home string, name string) string {
	return filepath.Join(agyConfigDir(home), "plugins", name)
}

func agyPluginRecordPath(home string) string {
	return filepath.Join(tackroomStateDir(home), "agy-plugins.json")
}

// nativePluginName reads the name in the first of the manifests that exists;
// "" when that one has no valid name.
func nativePluginName(root string, manifests []string) string {
	for _, rel := range manifests {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if !hasFile(path) {
			continue
		}
		var manifest struct {
			Name string `json:"name"`
		}
		if readJSONFile(path, &manifest) != nil || !pluginNamePattern.MatchString(manifest.Name) {
			return ""
		}
		return manifest.Name
	}
	return ""
}

// hasNativePluginManifest reports whether the checkout has a manifest any
// harness's CLI installs a native plugin from.
func hasNativePluginManifest(root string) bool {
	for _, manifests := range nativePluginManifests {
		for _, rel := range manifests {
			if hasFile(filepath.Join(root, filepath.FromSlash(rel))) {
				return true
			}
		}
	}
	return false
}

// nativePluginSources lists the sources agent installs as native plugins, and
// the plugin names two sources both declare (neither is installed). A source
// qualifies when the harness is detected, the source sets plugin: true and
// does not exclude the harness, keeps the default skill layout (a plugin
// carries all of its skills/ folder), and its checkout has a manifest the
// harness reads.
func nativePluginSources(cfg config, home string, agentName string) ([]nativePlugin, []string) {
	manifests, ok := nativePluginManifests[agentName]
	if !ok || !nativePluginAgentDetected(cfg, agentName) {
		return nil, nil
	}
	bySource := map[string][]string{}
	for _, src := range cfg.ExternalSkills {
		if !src.Plugin || stringInSlice(agentName, src.ExcludeAgents) {
			continue
		}
		if (src.SkillDir != "" && src.SkillDir != "skills") || len(src.SkillDirs) > 0 || len(src.Skills) > 0 {
			continue
		}
		cachePath := filepath.Join(externalCacheDir(home), sourceName(src))
		if !hasDir(filepath.Join(cachePath, ".git")) {
			continue
		}
		if name := nativePluginName(cachePath, manifests); name != "" {
			bySource[name] = append(bySource[name], sourceName(src))
		}
	}
	var plugins []nativePlugin
	var duplicates []string
	for name, sources := range bySource {
		if len(sources) > 1 {
			sort.Strings(sources)
			duplicates = append(duplicates, fmt.Sprintf("%s (%s)", name, strings.Join(sources, ", ")))
			continue
		}
		plugins = append(plugins, nativePlugin{Name: name, Source: sources[0]})
	}
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Name < plugins[j].Name })
	sort.Strings(duplicates)
	return plugins, duplicates
}

// nativePluginAgentDetected mirrors codexAgent: a configured agent that is
// detected counts even when disabled, so `--agents` syncs it.
func nativePluginAgentDetected(cfg config, agentName string) bool {
	for _, agent := range cfg.Agents {
		if normalizeAgentName(agent.Name) == agentName && isDetected(agent) {
			return true
		}
	}
	return false
}

// nativePluginSourceNames is the set of sources agent loads as native plugins,
// whose skills it therefore gets from the plugin rather than from links.
func nativePluginSourceNames(cfg config, home string, agentName string) map[string]bool {
	names := map[string]bool{}
	if agentName == agentCodex {
		plugins, _ := codexPluginSources(cfg, home)
		for _, p := range plugins {
			names[p.Source] = true
		}
		return names
	}
	plugins, _ := nativePluginSources(cfg, home, agentName)
	for _, p := range plugins {
		names[p.Source] = true
	}
	return names
}

// nativePluginPlan is the one description of what sync changes for a
// harness's native plugins; status reports it and sync applies it.
type nativePluginPlan struct {
	// Suffix turns a plugin name into its id in the harness.
	Suffix string
	// Marketplace is Claude Code's generated marketplace.json, nil when no
	// plugin is wanted; MarketplaceDrift is whether the file on disk differs.
	Marketplace      []byte
	MarketplaceDrift bool
	Register         bool
	Unregister       bool
	Add              []nativePlugin // plugins to install, or install again
	Remove           []string       // ids of installed plugins no longer wanted
	Managed          []string
	Disabled         []string
	Conflicts        []string
}

// planClaudeExternalPlugins reads Claude Code's own files; it never runs claude.
func planClaudeExternalPlugins(cfg config, home string) (nativePluginPlan, error) {
	plugins, _ := nativePluginSources(cfg, home, agentClaudeCode)
	plan := nativePluginPlan{Suffix: "@" + claudeExternalMarketplace}
	if len(plugins) > 0 {
		entries := make([]map[string]string, 0, len(plugins))
		for _, p := range plugins {
			entries = append(entries, map[string]string{"name": p.Name, "source": "./" + p.Source})
		}
		data, err := claudeExternalMarketplaceJSON(entries)
		if err != nil {
			return plan, err
		}
		plan.Marketplace = data
	}
	path := claudeExternalMarketplacePath(home)
	onDisk, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return plan, fmt.Errorf("read %s: %w", path, err)
	}
	plan.MarketplaceDrift = !bytes.Equal(onDisk, plan.Marketplace)

	pluginsDir := filepath.Join(home, ".claude", "plugins")
	knownPath := filepath.Join(pluginsDir, "known_marketplaces.json")
	knownData, err := os.ReadFile(knownPath)
	if err != nil && !os.IsNotExist(err) {
		return plan, fmt.Errorf("read %s: %w", knownPath, err)
	}
	// Nothing wanted and nothing of ours on disk: leave Claude Code's files unread.
	if len(plugins) == 0 && !plan.MarketplaceDrift && !bytes.Contains(knownData, []byte(claudeExternalMarketplace)) {
		return plan, nil
	}
	var known map[string]struct {
		Source struct {
			Source string `json:"source"`
			Path   string `json:"path"`
		} `json:"source"`
	}
	if len(knownData) > 0 {
		if err := json.Unmarshal(knownData, &known); err != nil {
			return plan, fmt.Errorf("parse %s: %w", knownPath, err)
		}
	}
	var installed struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	installedPath := filepath.Join(pluginsDir, "installed_plugins.json")
	if err := readJSONFile(installedPath, &installed); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return plan, fmt.Errorf("parse %s: %w", installedPath, err)
	}
	settings, err := readClaudeSettings(home)
	if err != nil {
		return plan, err
	}
	enabled, _ := asMap(settings["enabledPlugins"])

	root := externalCacheDir(home)
	registered := false
	if entry, ok := known[claudeExternalMarketplace]; ok {
		if entry.Source.Source != "directory" || (entry.Source.Path != root && !sameResolvedPath(entry.Source.Path, root)) {
			// Another tool's marketplace: leave it, and write nothing for plugins.
			if len(plugins) > 0 {
				plan.Conflicts = append(plan.Conflicts, fmt.Sprintf("marketplace %q is already registered in %s from another source", claudeExternalMarketplace, knownPath))
			}
			plan.Marketplace, plan.MarketplaceDrift = nil, false
			return plan, nil
		}
		registered = true
	}
	plan.Register = len(plugins) > 0 && !registered
	plan.Unregister = len(plugins) == 0 && registered

	wanted := map[string]bool{}
	for _, p := range plugins {
		id := p.Name + plan.Suffix
		wanted[id] = true
		_, isInstalled := installed.Plugins[id]
		if on, set := enabled[id].(bool); set && !on {
			plan.Disabled = append(plan.Disabled, id+" (disabled in settings)")
		} else if isInstalled {
			plan.Managed = append(plan.Managed, id)
		} else {
			plan.Add = append(plan.Add, p)
		}
	}
	for id := range installed.Plugins {
		if strings.HasSuffix(id, plan.Suffix) && !wanted[id] {
			plan.Remove = append(plan.Remove, id)
		}
	}
	sort.Strings(plan.Remove)
	sort.Strings(plan.Managed)
	sort.Strings(plan.Disabled)
	return plan, nil
}

// readAgyPluginRecord returns the plugins tackroom installed into Antigravity
// and the commit each was installed from; a missing file is an empty record.
func readAgyPluginRecord(home string) (map[string]string, error) {
	path := agyPluginRecordPath(home)
	record := map[string]string{}
	if err := readJSONFile(path, &record); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("parse %s: %w (fix it, or delete it to stop tracking Antigravity plugins tackroom installed)", path, err)
	}
	if record == nil { // the file holds null
		record = map[string]string{}
	}
	return record, nil
}

func writeAgyPluginRecord(home string, record map[string]string) error {
	path := agyPluginRecordPath(home)
	if len(record) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicConfigWrite(path, append(data, '\n'), 0o600)
}

// planAgyPlugins reads Antigravity's own files and tackroom's record; it
// never runs agy.
func planAgyPlugins(cfg config, home string) (nativePluginPlan, error) {
	plugins, _ := nativePluginSources(cfg, home, agentAgy)
	plan := nativePluginPlan{}
	record, err := readAgyPluginRecord(home)
	if err != nil {
		return plan, err
	}
	if len(plugins) == 0 && len(record) == 0 {
		return plan, nil
	}
	var settings struct {
		Plugins map[string]struct {
			Enabled *bool `json:"enabled"`
		} `json:"plugins"`
	}
	settingsPath := filepath.Join(agyConfigDir(home), "config.json")
	if err := readJSONFile(settingsPath, &settings); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return plan, fmt.Errorf("parse %s: %w", settingsPath, err)
	}
	wanted := map[string]bool{}
	for _, p := range plugins {
		wanted[p.Name] = true
		commit, owned := record[p.Name]
		installed := hasDir(agyPluginDir(home, p.Name))
		enabled := settings.Plugins[p.Name].Enabled
		switch {
		case installed && !owned:
			// The user's own install: leave it, and write nothing for plugins.
			plan.Conflicts = append(plan.Conflicts, fmt.Sprintf("plugin %q in %s was not installed by tackroom; remove it with `agy plugin uninstall %s`, or add agy to exclude_agents of %s", p.Name, agyPluginDir(home, p.Name), p.Name, p.Source))
		case enabled != nil && !*enabled:
			plan.Disabled = append(plan.Disabled, p.Name+" (disabled in config.json)")
		case installed && commit == externalSkillCommitFull(filepath.Join(externalCacheDir(home), p.Source)):
			plan.Managed = append(plan.Managed, p.Name)
		default:
			plan.Add = append(plan.Add, p)
		}
	}
	for name := range record {
		if !wanted[name] && hasDir(agyPluginDir(home, name)) {
			plan.Remove = append(plan.Remove, name)
		}
	}
	sort.Strings(plan.Remove)
	sort.Strings(plan.Managed)
	sort.Strings(plan.Disabled)
	return plan, nil
}

func claudeExternalMarketplaceJSON(entries []map[string]string) ([]byte, error) {
	data, err := json.MarshalIndent(map[string]interface{}{
		"name":     claudeExternalMarketplace,
		"owner":    map[string]string{"name": "tackroom"},
		"metadata": map[string]string{"description": "Plugins tackroom installs from external sources"},
		"plugins":  entries,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// withDeclinedPlugins is the plan's marketplace plus the entries on disk of
// the plugins whose removal the caller declined, so Claude Code still finds
// the plugins that stay installed.
func withDeclinedPlugins(plan nativePluginPlan, path string) ([]byte, error) {
	var wanted, onDisk struct {
		Plugins []map[string]string `json:"plugins"`
	}
	if err := json.Unmarshal(plan.Marketplace, &wanted); err != nil {
		return nil, err
	}
	if readJSONFile(path, &onDisk) != nil {
		return plan.Marketplace, nil
	}
	declined := map[string]bool{}
	for _, id := range plan.Remove {
		declined[strings.TrimSuffix(id, plan.Suffix)] = true
	}
	for _, entry := range onDisk.Plugins {
		if declined[entry["name"]] {
			wanted.Plugins = append(wanted.Plugins, entry)
		}
	}
	sort.Slice(wanted.Plugins, func(i, j int) bool { return wanted.Plugins[i]["name"] < wanted.Plugins[j]["name"] })
	return claudeExternalMarketplaceJSON(wanted.Plugins)
}

func augmentNativePluginReport(report *agentReport, agent agentConfig, cfg config, home string) error {
	var plan nativePluginPlan
	var err error
	switch normalizeAgentName(agent.Name) {
	case agentClaudeCode:
		plan, err = planClaudeExternalPlugins(cfg, home)
	case agentAgy:
		plan, err = planAgyPlugins(cfg, home)
	default:
		return nil
	}
	if err != nil {
		return err
	}
	for _, conflict := range plan.Conflicts {
		report.Conflicts = append(report.Conflicts, "plugins: "+conflict)
	}
	if plan.Register || (plan.Marketplace != nil && plan.MarketplaceDrift) {
		report.MissingPlugin = append(report.MissingPlugin, "marketplace "+claudeExternalMarketplace)
	}
	for _, p := range plan.Add {
		report.MissingPlugin = append(report.MissingPlugin, p.Name+plan.Suffix)
	}
	if plan.Unregister || (plan.Marketplace == nil && plan.MarketplaceDrift) {
		report.StalePlugin = append(report.StalePlugin, "marketplace "+claudeExternalMarketplace)
	}
	report.StalePlugin = append(report.StalePlugin, plan.Remove...)
	report.ManagedPlugin = append(report.ManagedPlugin, plan.Managed...)
	report.DisabledPlugin = append(report.DisabledPlugin, plan.Disabled...)
	report.AddsPlugin = append([]string{}, report.MissingPlugin...)
	report.RemovesPlugin = append([]string{}, report.StalePlugin...)
	return nil
}

// nativePluginRun runs `<cli> plugin <args>` with HOME pinned to the home
// tackroom manages, and without CLAUDE_CONFIG_DIR, which would move Claude
// Code's files away from ~/.claude; a var so tests can stand in for the CLI.
var nativePluginRun = func(cli string, home string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, append([]string{"plugin"}, args...)...)
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "HOME="+home)
	return cmd.CombinedOutput()
}

// nativePluginRunner finds the harness CLI and returns a runner that backs up
// configPath before its first call and turns a failure into one line.
func nativePluginRunner(cfg config, home string, agentName string, configPath string) (func(args ...string) error, error) {
	detect := agentName
	for _, agent := range cfg.Agents {
		if normalizeAgentName(agent.Name) == agentName && agent.Detect != "" {
			detect = agent.Detect
		}
	}
	cli, err := exec.LookPath(detect)
	if err != nil {
		return nil, fmt.Errorf("%s plugins: %s not found on PATH", agentName, detect)
	}
	backedUp := false
	return func(args ...string) error {
		if !backedUp {
			if err := backupNativeConfig(configPath, newConflictBackupDir(home), home); err != nil {
				return fmt.Errorf("%s plugins: back up %s: %w", agentName, configPath, err)
			}
			backedUp = true
		}
		out, err := nativePluginRun(cli, home, args...)
		if err != nil {
			reason := strings.TrimSpace(string(out))
			if reason == "" {
				reason = err.Error()
			} else if lines := strings.Split(reason, "\n"); len(lines) > 1 {
				reason = strings.TrimSpace(lines[len(lines)-1])
			}
			return fmt.Errorf("%s plugins: %s plugin %s: %s", agentName, detect, strings.Join(args, " "), reason)
		}
		return nil
	}, nil
}

// syncClaudeExternalPlugins applies the current plan. Removals are skipped when
// the caller declined them (setup's confirmation, the view's destructive list).
func syncClaudeExternalPlugins(cfg config, home string, allowRemovals bool) error {
	plan, err := planClaudeExternalPlugins(cfg, home)
	if err != nil {
		return err
	}
	if len(plan.Conflicts) > 0 {
		return fmt.Errorf("claude plugins: %s", strings.Join(plan.Conflicts, "; "))
	}
	path := claudeExternalMarketplacePath(home)
	marketplace, drift := plan.Marketplace, plan.MarketplaceDrift
	if !allowRemovals && len(plan.Remove) > 0 && marketplace != nil {
		if marketplace, err = withDeclinedPlugins(plan, path); err != nil {
			return fmt.Errorf("claude plugins: %w", err)
		}
		onDisk, _ := os.ReadFile(path)
		drift = !bytes.Equal(onDisk, marketplace)
	}
	if marketplace != nil && drift {
		if err := atomicConfigWrite(path, marketplace, 0o644); err != nil {
			return fmt.Errorf("claude plugins: write %s: %w", path, err)
		}
	}
	removePlugins := allowRemovals && (len(plan.Remove) > 0 || plan.Unregister)
	if plan.Register || len(plan.Add) > 0 || removePlugins {
		run, err := nativePluginRunner(cfg, home, agentClaudeCode, claudeHooksConfigPath(home))
		if err != nil {
			return err
		}
		if plan.Register {
			if err := run("marketplace", "add", externalCacheDir(home)); err != nil {
				return err
			}
		}
		for _, p := range plan.Add {
			if err := run("install", p.Name+plan.Suffix); err != nil {
				return err
			}
		}
		if removePlugins {
			for _, id := range plan.Remove {
				if err := run("uninstall", id); err != nil {
					return err
				}
			}
			if plan.Unregister {
				if err := run("marketplace", "remove", claudeExternalMarketplace); err != nil {
					return err
				}
			}
		}
	}
	if allowRemovals && plan.Marketplace == nil && plan.MarketplaceDrift {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("claude plugins: %w", err)
		}
		// Best effort: the directory tackroom made for it, when empty.
		_ = os.Remove(filepath.Dir(path))
	}
	return nil
}

// syncAgyPlugins applies the current plan and keeps the record to what is
// installed. Removals are skipped when the caller declined them.
func syncAgyPlugins(cfg config, home string, allowRemovals bool) error {
	plan, err := planAgyPlugins(cfg, home)
	if err != nil {
		return err
	}
	if len(plan.Conflicts) > 0 {
		return fmt.Errorf("agy plugins: %s", strings.Join(plan.Conflicts, "; "))
	}
	record, err := readAgyPluginRecord(home)
	if err != nil {
		return err
	}
	removePlugins := allowRemovals && len(plan.Remove) > 0
	if len(plan.Add) > 0 || removePlugins {
		run, err := nativePluginRunner(cfg, home, agentAgy, filepath.Join(agyConfigDir(home), "config.json"))
		if err != nil {
			return err
		}
		for _, p := range plan.Add {
			checkout := filepath.Join(externalCacheDir(home), p.Source)
			if _, owned := record[p.Name]; !owned {
				// Claim the name before installing, so a run cut short after
				// the install still owns the plugin and the next sync
				// installs it again over its unknown ("") commit.
				record[p.Name] = ""
				if err := writeAgyPluginRecord(home, record); err != nil {
					return err
				}
			}
			if err := run("install", checkout); err != nil {
				return err
			}
			if !hasDir(agyPluginDir(home, p.Name)) {
				return fmt.Errorf("agy plugins: agy plugin install %s did not install %s into %s", checkout, p.Name, agyPluginDir(home, p.Name))
			}
			record[p.Name] = externalSkillCommitFull(checkout)
			if err := writeAgyPluginRecord(home, record); err != nil {
				return err
			}
		}
		if removePlugins {
			for _, name := range plan.Remove {
				if err := run("uninstall", name); err != nil {
					return err
				}
				delete(record, name)
				if err := writeAgyPluginRecord(home, record); err != nil {
					return err
				}
			}
		}
	}
	// Forget plugins that are gone from Antigravity and no longer wanted, so a
	// later install of the same name by hand is never taken for tackroom's.
	wanted := map[string]bool{}
	plugins, _ := nativePluginSources(cfg, home, agentAgy)
	for _, p := range plugins {
		wanted[p.Name] = true
	}
	forgot := false
	for name := range record {
		if !wanted[name] && !hasDir(agyPluginDir(home, name)) {
			delete(record, name)
			forgot = true
		}
	}
	if forgot {
		return writeAgyPluginRecord(home, record)
	}
	return nil
}

func applyNativePluginSync(reports []agentReport, cfg config, home string) error {
	for _, report := range reports {
		if !report.Detected {
			continue
		}
		allowRemovals := len(report.RemovesPlugin) > 0
		var err error
		switch normalizeAgentName(report.Name) {
		case agentClaudeCode:
			if len(report.AddsPlugin)+len(report.RemovesPlugin) == 0 {
				continue
			}
			err = syncClaudeExternalPlugins(cfg, home, allowRemovals)
		case agentAgy:
			// Always: it also forgets plugins that are gone from Antigravity.
			err = syncAgyPlugins(cfg, home, allowRemovals)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
