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
// Tested with Claude Code 2.1.347.

const claudeExternalMarketplace = "tackroom-external"

// nativePlugin is one external source installed as a plugin in a harness.
type nativePlugin struct {
	Name   string // the plugin's name in the harness
	Source string // external source name: its checkout under external/
}

// nativePluginManifests lists, per harness, where its CLI reads a plugin's
// name, in the order it looks.
var nativePluginManifests = map[string][]string{
	agentClaudeCode: {".claude-plugin/plugin.json"},
}

func claudeExternalMarketplacePath(home string) string {
	return filepath.Join(externalCacheDir(home), ".claude-plugin", "marketplace.json")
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
	if normalizeAgentName(agent.Name) != agentClaudeCode {
		return nil
	}
	plan, err := planClaudeExternalPlugins(cfg, home)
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

func applyNativePluginSync(reports []agentReport, cfg config, home string) error {
	for _, report := range reports {
		if !report.Detected {
			continue
		}
		if normalizeAgentName(report.Name) != agentClaudeCode || len(report.AddsPlugin)+len(report.RemovesPlugin) == 0 {
			continue
		}
		if err := syncClaudeExternalPlugins(cfg, home, len(report.RemovesPlugin) > 0); err != nil {
			return err
		}
	}
	return nil
}
