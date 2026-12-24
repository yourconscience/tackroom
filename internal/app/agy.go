package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Antigravity App and Antigravity CLI share ~/.gemini/config for global skills,
// custom agents, MCP servers, and hooks (https://antigravity.google/docs/skills).

// agyHookEvent maps canonical (Claude Code) events to Antigravity CLI's hook
// events. The matcher-group form applies to the tool events only.
func agyHookEvent(event string) (name string, toolEvent bool, ok bool) {
	switch event {
	case "SessionStart", "Stop", "PreInvocation", "PostInvocation":
		return event, false, true
	case "PreToolUse", "PostToolUse":
		return event, true, true
	}
	return "", false, false
}

// agyHookEntry renders one tackroom hook as a named hooks.json entry:
// {"<name>": {"enabled": true, "<Event>": [...]}}.
func agyHookEntry(hook hookConfig) (map[string]interface{}, bool) {
	event, toolEvent, ok := agyHookEvent(hook.Event)
	if !ok {
		return nil, false
	}
	handler := map[string]interface{}{"type": "command", "command": hook.Command}
	if hook.Timeout > 0 {
		handler["timeout"] = hook.Timeout
	}
	var items []interface{}
	if toolEvent {
		items = []interface{}{map[string]interface{}{"matcher": "*", "hooks": []interface{}{handler}}}
	} else {
		items = []interface{}{handler}
	}
	return map[string]interface{}{"enabled": true, event: items}, true
}

func readAgyHooks(path string) (map[string]interface{}, error) {
	raw := map[string]interface{}{}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return raw, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := parseJSONConfig(path, data, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return raw, nil
}

func inspectAgyHook(hook hookConfig, p harnessPaths) (string, error) {
	want, ok := agyHookEntry(hook)
	if !ok {
		return stateUnsupported, nil
	}
	raw, err := readAgyHooks(p.Hooks)
	if err != nil {
		return stateMissing, err
	}
	have, exists := raw[hook.Name]
	if !exists {
		return stateMissing, nil
	}
	a, _ := json.Marshal(have)
	b, _ := json.Marshal(want)
	if string(a) == string(b) {
		return stateSynced, nil
	}
	return stateDrifted, nil
}

func patchAgyHook(hook hookConfig, p harnessPaths) error {
	entry, ok := agyHookEntry(hook)
	if !ok {
		return nil
	}
	path := p.Hooks
	raw, err := readAgyHooks(path)
	if err != nil {
		return err
	}
	raw[hook.Name] = entry
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// agyHookCommands returns event -> commands for one named hooks.json entry.
func agyHookCommands(named map[string]interface{}) map[string][]string {
	out := map[string][]string{}
	for event, itemsRaw := range named {
		items, _ := itemsRaw.([]interface{})
		for _, itemRaw := range items {
			item, _ := itemRaw.(map[string]interface{})
			handlers := []interface{}{item}
			if nested, ok := item["hooks"].([]interface{}); ok {
				handlers = nested
			}
			for _, handlerRaw := range handlers {
				handler, _ := handlerRaw.(map[string]interface{})
				if command, _ := handler["command"].(string); strings.TrimSpace(command) != "" {
					out[event] = append(out[event], command)
				}
			}
		}
	}
	return out
}

// readAgyNativeHooks lists every command in hooks.json for `hook list`.
func readAgyNativeHooks(agent string, path string) ([]nativeHookEntry, error) {
	raw, err := readAgyHooks(path)
	if err != nil {
		return nil, err
	}
	var entries []nativeHookEntry
	for _, nameRaw := range raw {
		named, _ := nameRaw.(map[string]interface{})
		for event, commands := range agyHookCommands(named) {
			for _, command := range commands {
				entries = append(entries, nativeHookEntry{Agent: agent, Event: event, Command: command, ConfigPath: path})
			}
		}
	}
	return entries, nil
}

// removeAgyNativeHookEntries removes the matching event+command handlers from
// hooks.json and drops each named entry only once it holds no handlers, so
// unrelated events and commands in the same entry survive.
func removeAgyNativeHookEntries(path string, entries []nativeHookEntry) (bool, error) {
	raw, err := readAgyHooks(path)
	if err != nil {
		return false, err
	}
	changed := false
	for name, nameRaw := range raw {
		named, ok := nameRaw.(map[string]interface{})
		if !ok {
			continue
		}
		events := 0
		for event, itemsRaw := range named {
			items, ok := itemsRaw.([]interface{})
			if !ok {
				// "enabled" and other non-event fields stay untouched.
				continue
			}
			events++
			kept := filterAgyHookItems(event, items, entries)
			if len(kept) == len(items) {
				continue
			}
			changed = true
			if len(kept) == 0 {
				delete(named, event)
				continue
			}
			named[event] = kept
		}
		if events > 0 && !hasAgyHookEvent(named) {
			delete(raw, name)
		}
	}
	if !changed {
		return false, nil
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return false, fmt.Errorf("marshal %s: %w", path, err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		return false, fmt.Errorf("write %s: %w", path, err)
	}
	return true, nil
}

func hasAgyHookEvent(named map[string]interface{}) bool {
	for _, itemsRaw := range named {
		if _, ok := itemsRaw.([]interface{}); ok {
			return true
		}
	}
	return false
}

// filterAgyHookItems drops the handlers for one event that match entries of the
// same event, including handlers nested in a matcher group.
func filterAgyHookItems(event string, items []interface{}, entries []nativeHookEntry) []interface{} {
	kept := make([]interface{}, 0, len(items))
	for _, itemRaw := range items {
		item, ok := itemRaw.(map[string]interface{})
		if !ok {
			kept = append(kept, itemRaw)
			continue
		}
		nested, nestedOK := item["hooks"].([]interface{})
		if !nestedOK {
			if !agyHookHandlerMatches(event, item, entries) {
				kept = append(kept, item)
			}
			continue
		}
		handlers := make([]interface{}, 0, len(nested))
		for _, handlerRaw := range nested {
			handler, ok := handlerRaw.(map[string]interface{})
			if !ok || !agyHookHandlerMatches(event, handler, entries) {
				handlers = append(handlers, handlerRaw)
			}
		}
		if len(nested) > 0 && len(handlers) == 0 {
			continue
		}
		if len(handlers) != len(nested) {
			item["hooks"] = handlers
		}
		kept = append(kept, item)
	}
	return kept
}

func agyHookHandlerMatches(event string, handler map[string]interface{}, entries []nativeHookEntry) bool {
	command, _ := handler["command"].(string)
	if strings.TrimSpace(command) == "" {
		return false
	}
	for _, entry := range entries {
		if entry.Event == event && hookCommandMatches(command, entry.Command) {
			return true
		}
	}
	return false
}

// checkAgyDuplicateSkills warns when a skill sits in more than one global root
// Antigravity CLI loads: ~/.gemini/config/skills (shared with Antigravity App),
// ~/.gemini/antigravity-cli/skills (legacy CLI-only), and ~/.gemini/skills
// (Gemini CLI).
func checkAgyDuplicateSkills(_ string, home string, cfg config) checkResult {
	const name = "agy duplicate skills"
	if !isAgentDetected(cfg, agentAgy) {
		return checkResult{name, checkStatusPass, agentAgy + " not detected, skipped"}
	}
	roots := []struct {
		label string
		dir   string
	}{
		{"~/.gemini/config/skills", agentConfig{Name: agentAgy}.paths(home).Skills},
		{"~/.gemini/antigravity-cli/skills", filepath.Join(harnessDir(agentAgy, home), "antigravity-cli", "skills")},
		{"~/.gemini/skills", agentConfig{Name: agentGemini}.paths(home).Skills},
	}
	locations := map[string][]string{}
	for _, r := range roots {
		for skill := range openCodeSkillDirNames(r.dir) {
			locations[skill] = append(locations[skill], r.label)
		}
	}
	var dups []string
	for skill, dirs := range locations {
		if len(dirs) > 1 {
			dups = append(dups, fmt.Sprintf("%s (%s)", skill, strings.Join(dirs, " + ")))
		}
	}
	if len(dups) > 0 {
		sort.Strings(dups)
		return checkResult{name, checkStatusWarn, fmt.Sprintf("duplicate skills loaded by agy: %s", strings.Join(dups, ", "))}
	}
	return checkResult{name, checkStatusPass, "no duplicate skill listings"}
}

// checkAgyLegacyAgents warns when ~/.gemini/agents contains role files while
// agy is active. Antigravity loads ~/.gemini/agents alongside
// ~/.gemini/config/agents, and legacy Gemini CLI role files use tool names
// (such as run_shell_command, replace, grep_search) that Antigravity does not
// recognize. Roles sync writes there for an enabled Gemini CLI are not legacy.
func checkAgyLegacyAgents(repoRoot string, home string, cfg config) checkResult {
	const name = "agy legacy agents"
	if !isAgentDetected(cfg, agentAgy) {
		return checkResult{name, checkStatusPass, agentAgy + " not detected, skipped"}
	}
	legacyDir := agentConfig{Name: agentGemini}.paths(home).Roles
	entries, err := os.ReadDir(legacyDir)
	if err != nil {
		if os.IsNotExist(err) {
			return checkResult{name, checkStatusPass, "no legacy agents in ~/.gemini/agents"}
		}
		return checkResult{name, checkStatusWarn, fmt.Sprintf("read %s: %v", legacyDir, err)}
	}
	managed := map[string]bool{}
	for _, agent := range cfg.Agents {
		if agent.Name != agentGemini || !agent.Enabled || !isDetected(agent) {
			continue
		}
		roles, err := expectedAgentRoles(repoRoot, agent)
		if err != nil {
			return checkResult{name, checkStatusWarn, fmt.Sprintf("read shared roles: %v", err)}
		}
		for _, role := range roles {
			managed[role.Target] = true
		}
	}
	var found []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || managed[filepath.Join(legacyDir, entry.Name())] {
			continue
		}
		found = append(found, strings.TrimSuffix(entry.Name(), ".md"))
	}
	if len(found) > 0 {
		sort.Strings(found)
		return checkResult{name, checkStatusWarn, fmt.Sprintf("%d legacy role file(s) in ~/.gemini/agents (%s); move roles to ~/.gemini/config/agents via tackroom agent_root and remove stale Gemini CLI copies", len(found), strings.Join(found, ", "))}
	}
	return checkResult{name, checkStatusPass, "no legacy agents in ~/.gemini/agents"}
}

// checkAgyRuleSize checks ~/.gemini/GEMINI.md against Antigravity's documented
// 24 KB per-rule limit (https://antigravity.google/docs/migration/claude-code/).
func checkAgyRuleSize(_ string, home string, cfg config) checkResult {
	const (
		name  = "agy rule size"
		limit = 24 * 1024
	)
	if !isAgentDetected(cfg, agentAgy) {
		return checkResult{name, checkStatusPass, agentAgy + " not detected, skipped"}
	}
	path := agentConfig{Name: agentAgy}.paths(home).RootDoc
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return checkResult{name, checkStatusPass, "no ~/.gemini/GEMINI.md"}
		}
		return checkResult{name, checkStatusFail, err.Error()}
	}
	sizeKB := float64(info.Size()) / 1024.0
	limitKB := float64(limit) / 1024.0
	if info.Size() > limit {
		return checkResult{name, checkStatusWarn, fmt.Sprintf("~/.gemini/GEMINI.md is %.1fKB / %.1fKB Antigravity limit; split into skills or focused rules", sizeKB, limitKB)}
	}
	return checkResult{name, checkStatusPass, fmt.Sprintf("~/.gemini/GEMINI.md %.1fKB / %.1fKB limit", sizeKB, limitKB)}
}
