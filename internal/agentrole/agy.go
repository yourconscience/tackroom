package agentrole

import (
	"slices"
	"strings"
)

// agyToolMapping maps canonical (Claude) tool names to the tool names an
// Antigravity custom agent takes in `tools`. The names and the mapping are the
// ones Antigravity CLI's own guide for importing Claude Code subagents gives
// (agy 1.5.19); https://antigravity.google/docs/subagents names read_file,
// edit_file, write_file and run_command. Names without an equivalent are
// dropped, because an unknown tool name can hang a subagent.
var agyToolMapping = map[string]string{
	"bash":      "run_command",
	"edit":      "edit_file",
	"glob":      "read_file",
	"grep":      "read_file",
	"multiedit": "edit_file",
	"read":      "read_file",
	"webfetch":  "search_web",
	"websearch": "search_web",
	"write":     "write_file",
}

// agyAllTools is what that guide writes for an agent that had no tools key,
// meaning every tool. Antigravity gives an agent without `tools` only a small
// read-only set (checked in agy 1.5.19: no edit_file, write_file or
// run_command).
var agyAllTools = []string{"read_file", "edit_file", "write_file", "run_command", "manage_task", "search_web"}

// renderAgy writes an Antigravity custom agent (~/.gemini/config/agents/<name>.md),
// shared by both Antigravity App and Antigravity CLI (agy).
func renderAgy(role Role) (string, error) {
	model := strings.TrimSpace(role.Agy.Model)
	if model == "" {
		model = agyModelFor(role.Model)
	}
	// An empty agy.tools is a choice of no tools, not a missing override.
	tools := role.Agy.Tools
	if tools == nil {
		if role.Tools == nil {
			tools = agyAllTools
		} else {
			tools = mappedTools(role.Tools, agyToolMapping)
			// The guide maps Bash to run_command and manage_task, which
			// handles the commands run_command starts in the background.
			if slices.Contains(tools, "run_command") {
				tools = append(tools, "manage_task")
			}
		}
	}

	var b strings.Builder
	b.WriteString("---\n")
	writeYAMLScalar(&b, "name", role.Name)
	writeYAMLScalar(&b, "description", role.Description)
	writeYAMLScalar(&b, "model", model)
	if role.Agy.Subagent != nil {
		writeYAMLBool(&b, "subagent", *role.Agy.Subagent)
	}
	if role.Agy.MainAgent != nil {
		writeYAMLBool(&b, "mainAgent", *role.Agy.MainAgent)
	}
	writeYAMLScalar(&b, "commandExecutionPolicy", role.Agy.CommandExecutionPolicy)
	if len(tools) > 0 {
		b.WriteString("tools:\n")
		for _, tool := range tools {
			writeYAMLListItem(&b, tool)
		}
	} else {
		b.WriteString("tools: []\n")
	}
	writeGeneratedMarkdownBody(&b, role)
	return b.String(), nil
}

// agyModelFor maps canonical tiers or Antigravity's native tier values
// (inherit, flash_lite, flash, pro). Arbitrary vendor model IDs are omitted so
// Antigravity falls back to inherit unless set explicitly via agy.model.
func agyModelFor(model string) string {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "inherit", "flash_lite", "flash", "pro":
		return strings.ToLower(strings.TrimSpace(model))
	case "fast", "haiku":
		return "flash"
	case "balanced", "sonnet":
		return "inherit"
	case "strong", "opus":
		return "pro"
	default:
		return ""
	}
}
