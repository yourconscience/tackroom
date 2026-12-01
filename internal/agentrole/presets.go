package agentrole

import "strings"

// PresetSpec defines the model and effort a role preset resolves to for one
// tier or role name.
type PresetSpec struct {
	Provider string
	Model    string
	Effort   string
}

type modelPreset struct {
	tiers map[string]PresetSpec
	roles map[string]PresetSpec
}

// presetOrder defines the documented, sorted list of built-in role presets.
var presetOrder = []string{
	"anthropic",
	"openai",
	"google",
	"grok",
	"deepseek",
	"chinese",
	"us",
}

// builtinPresets holds the built-in model family presets for role rendering.
var builtinPresets = map[string]modelPreset{
	"anthropic": {
		tiers: map[string]PresetSpec{
			"fast":     {Provider: "anthropic", Model: "claude-haiku-5-5", Effort: "low"},
			"balanced": {Provider: "anthropic", Model: "claude-sonnet-5-5", Effort: "medium"},
			"strong":   {Provider: "anthropic", Model: "claude-opus-5-5", Effort: "high"},
		},
	},
	"openai": {
		tiers: map[string]PresetSpec{
			"fast":     {Provider: "openai", Model: "gpt-5.6-luna", Effort: "low"},
			"balanced": {Provider: "openai", Model: "gpt-6-luna", Effort: "medium"},
			"strong":   {Provider: "openai", Model: "gpt-6.1-sol", Effort: "high"},
		},
	},
	"google": {
		tiers: map[string]PresetSpec{
			"fast":     {Provider: "google", Model: "gemini-4-hydrogen", Effort: "low"},
			"balanced": {Provider: "google", Model: "gemini-4-carbon", Effort: "medium"},
			"strong":   {Provider: "google", Model: "gemini-4-neon", Effort: "high"},
		},
	},
	"grok": {
		tiers: map[string]PresetSpec{
			"fast":     {Provider: "x-ai", Model: "grok-4.5", Effort: "low"},
			"balanced": {Provider: "x-ai", Model: "grok-4.6", Effort: "medium"},
			"strong":   {Provider: "x-ai", Model: "grok-4.7", Effort: "high"},
		},
	},
	"deepseek": {
		tiers: map[string]PresetSpec{
			"fast":     {Provider: "deepseek", Model: "deepseek-v4.1-flash", Effort: "low"},
			"balanced": {Provider: "deepseek", Model: "deepseek-v4-flash", Effort: "high"},
			"strong":   {Provider: "deepseek", Model: "deepseek-v4-pro", Effort: "high"},
		},
	},
	"chinese": {
		tiers: map[string]PresetSpec{
			"fast":     {Provider: "deepseek", Model: "deepseek-v4.1-flash", Effort: "low"},
			"balanced": {Provider: "z-ai", Model: "glm-5.3", Effort: "high"},
			"strong":   {Provider: "moonshotai", Model: "kimi-k3.1-pro", Effort: "high"},
		},
		roles: map[string]PresetSpec{
			"researcher": {Provider: "qwen", Model: "qwen4-max", Effort: "medium"},
			"reviewer":   {Provider: "deepseek", Model: "deepseek-v4-pro", Effort: "high"},
		},
	},
	"us": {
		tiers: map[string]PresetSpec{
			"fast":     {Provider: "google", Model: "gemini-4-hydrogen", Effort: "low"},
			"balanced": {Provider: "anthropic", Model: "claude-sonnet-5-5", Effort: "medium"},
			"strong":   {Provider: "anthropic", Model: "claude-opus-5-5", Effort: "high"},
		},
		roles: map[string]PresetSpec{
			"reviewer":   {Provider: "openai", Model: "gpt-6.1-sol", Effort: "high"},
			"researcher": {Provider: "google", Model: "gemini-4-neon", Effort: "medium"},
		},
	},
}

// PresetNames returns the names of all built-in role model presets.
func PresetNames() []string {
	out := make([]string, len(presetOrder))
	copy(out, presetOrder)
	return out
}

// NormalizePreset canonicalizes a preset name.
func NormalizePreset(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// IsValidPreset reports whether name is a built-in role model preset.
func IsValidPreset(name string) bool {
	_, ok := builtinPresets[NormalizePreset(name)]
	return ok
}

// ApplyPreset resolves a role's model and effort for a harness using a named
// built-in preset. Explicit per-harness overrides and non-tier exact models on
// the role always take precedence. A preset entry the harness cannot run (see
// harnessVendor) is skipped.
func ApplyPreset(role Role, harness string, presetName string) Role {
	preset, ok := builtinPresets[NormalizePreset(presetName)]
	if !ok {
		return role
	}
	h := strings.ToLower(strings.TrimSpace(harness))
	if hasHarnessModelOverride(role, h) {
		return role
	}
	rawModel := strings.TrimSpace(role.Model)
	if rawModel != "" && !canonicalModelTier(rawModel) {
		return role
	}

	tier := normalizeModelTier(rawModel)
	useRoleDefault := tier == ""
	if useRoleDefault {
		tier = defaultTierForRole(role.Name)
	}

	// Antigravity agent.md only accepts tier names (inherit, flash, pro).
	if h == "agy" {
		role.Model = agyModelFor(tier)
		return role
	}

	spec, found := preset.tiers[tier]
	found = found && harnessRuns(h, spec)
	if useRoleDefault && preset.roles != nil {
		if roleSpec, ok := preset.roles[strings.ToLower(strings.TrimSpace(role.Name))]; ok && harnessRuns(h, roleSpec) {
			spec = roleSpec
			found = true
		}
	}
	if !found {
		return role
	}

	role.Model = formatPresetModel(h, spec)
	if strings.TrimSpace(role.Effort) == "" && spec.Effort != "" {
		role.Effort = spec.Effort
	}
	return role
}

func defaultTierForRole(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "architect", "reviewer":
		return "strong"
	case "evaluator", "explore", "quick_task":
		return "fast"
	default:
		return "balanced"
	}
}

// harnessVendor names the provider of the only models a harness runs. A preset
// entry from another provider is skipped there, so the role keeps what that
// harness does with a tier.
var harnessVendor = map[string]string{
	"claude": "anthropic",
	"codex":  "openai",
	"gemini": "google",
	"grok":   "x-ai",
}

func harnessRuns(harness string, spec PresetSpec) bool {
	vendor, ok := harnessVendor[harness]
	return !ok || vendor == spec.Provider
}

func formatPresetModel(harness string, spec PresetSpec) string {
	switch harness {
	case "omp", "opencode", "pi":
		if spec.Provider != "" {
			return spec.Provider + "/" + spec.Model
		}
	}
	return spec.Model
}

func hasHarnessModelOverride(role Role, harness string) bool {
	switch harness {
	case "claude":
		return strings.TrimSpace(role.Claude.Model) != ""
	case "codex":
		return strings.TrimSpace(role.Codex.Model) != ""
	case "droid":
		return strings.TrimSpace(role.Droid.Model) != ""
	case "opencode":
		return strings.TrimSpace(role.Opencode.Model) != ""
	case "pi":
		return strings.TrimSpace(role.Pi.Model) != ""
	case "omp":
		return strings.TrimSpace(role.OMP.Model) != ""
	case "qwen-code":
		return strings.TrimSpace(role.Qwen.Model) != ""
	case "cursor":
		return strings.TrimSpace(role.Cursor.Model) != ""
	case "copilot":
		return strings.TrimSpace(role.Copilot.Model) != ""
	case "grok":
		return strings.TrimSpace(role.Grok.Model) != ""
	case "gemini":
		return strings.TrimSpace(role.Gemini.Model) != ""
	case "agy":
		return strings.TrimSpace(role.Agy.Model) != ""
	default:
		return false
	}
}
