package app

// cursorHookEvent maps canonical (Claude Code) events to Cursor's hook names,
// following Cursor's own Claude Code compatibility table.
func cursorHookEvent(event string) (string, bool) {
	switch event {
	case "SessionStart":
		return "sessionStart", true
	case "SessionEnd":
		return "sessionEnd", true
	case "Stop":
		return "stop", true
	case "PreToolUse":
		return "preToolUse", true
	case "PostToolUse":
		return "postToolUse", true
	case "UserPromptSubmit":
		return "beforeSubmitPrompt", true
	case "SubagentStop":
		return "subagentStop", true
	case "PreCompact":
		return "preCompact", true
	}
	return "", false
}

func inspectCursorHook(hook hookConfig, p harnessPaths) (string, error) {
	event, ok := cursorHookEvent(hook.Event)
	if !ok {
		return stateUnsupported, nil
	}
	return inspectVersionedHookFile(p.Hooks, event, hook)
}

func patchCursorHook(hook hookConfig, p harnessPaths) error {
	event, ok := cursorHookEvent(hook.Event)
	if !ok {
		return nil
	}
	return patchVersionedHookFile(p.Hooks, event, hook)
}
