package agentrole

import "strings"

// agyToolMapping maps canonical (Claude) tool names to Antigravity's verified
// built-in tool names (https://antigravity.google/docs/subagents). Unmapped
// names such as Glob or Grep are dropped because Antigravity docs warn that
// unknown tool names can hang a subagent.
var agyToolMapping = map[string]string{
	"bash":      "run_command",
	"edit":      "edit_file",
	"read":      "read_file",
	"websearch": "search_web",
	"write":     "write_file",
}

// renderAgy writes an Antigravity custom agent (~/.gemini/config/agents/<name>.md),
// shared by both Antigravity App and Antigravity CLI (agy).
func renderAgy(role Role) (string, error) {
	model := strings.TrimSpace(role.Agy.Model)
	if model == "" {
		model = agyModelFor(role.Model)
	}
	tools := role.Agy.Tools
	if len(tools) == 0 {
		tools = mappedTools(role.Tools, agyToolMapping)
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
	} else if role.Tools != nil {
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
