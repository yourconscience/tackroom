package app

import "testing"

// Kept beside the checks in e2e: only a run on macOS reaches this name, and CI
// runs on Linux.
func TestHerdrCommandAppliesUsesManifestPlatformNames(t *testing.T) {
	if !herdrCommandApplies([]string{"macos"}, "darwin") {
		t.Fatal("macos command should apply on darwin")
	}
	if herdrCommandApplies([]string{"windows"}, "darwin") {
		t.Fatal("windows command should not apply on darwin")
	}
}
