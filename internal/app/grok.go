package app

func inspectGrokHook(hook hookConfig, p harnessPaths) (string, error) {
	return inspectNestedJSONHook(p.Hooks, hook)
}

func patchGrokHook(hook hookConfig, p harnessPaths) error {
	return patchNestedJSONHook(p.Hooks, hook)
}
