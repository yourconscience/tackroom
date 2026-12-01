package agentrole

import "strings"

func renderClaude(role Role) (string, error) {
	model := strings.TrimSpace(role.Claude.Model)
	if model == "" {
		model = claudeModelFor(role.Model)
	}
	var b strings.Builder
	b.WriteString("---\n")
	writeYAMLScalar(&b, "name", role.Name)
	writeYAMLScalar(&b, "description", role.Description)
	writeYAMLScalar(&b, "model", model)
	writeYAMLScalar(&b, "effort", role.Effort)
	if len(role.Tools) > 0 {
		b.WriteString("tools: ")
		b.WriteString(strings.Join(role.Tools, ", "))
		b.WriteString("\n")
	} else if noTools(role) {
		// Without a tools key Claude Code grants every tool.
		b.WriteString("tools: []\n")
	}
	writeYAMLScalar(&b, "color", role.Color)
	writeGeneratedMarkdownBody(&b, role)
	return b.String(), nil
}

func claudeModelFor(model string) string {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "fast":
		return "haiku"
	case "balanced":
		return "sonnet"
	case "strong":
		return "opus"
	default:
		return strings.TrimSpace(model)
	}
}
