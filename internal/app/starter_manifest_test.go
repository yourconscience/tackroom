package app

import (
	"os"
	"path/filepath"
	"testing"
)

// Kept beside the checks in e2e: a root from before the manifest is recognized
// by hashes of files that old releases shipped, and the repository no longer
// holds those files for a check to put in place.
func TestReconcileStarterSetRemovesRetiredFilesOnlyWhenUnmodified(t *testing.T) {
	root := t.TempDir()
	legacy := map[string][]string{
		"memory/lib/retired.py": {fileHash([]byte("retired v1\n"))},
		"memory/lib/edited.py":  {fileHash([]byte("edited v1\n"))},
	}
	for path, content := range map[string]string{"retired.py": "retired v1\n", "edited.py": "edited by the user\n", "mine.py": "written by the user\n"} {
		if err := os.MkdirAll(filepath.Join(root, "memory", "lib"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "memory", "lib", path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	changes, err := reconcileStarterSet(root, nil, legacy, setupIO{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Removed) != 1 || changes.Removed[0] != "memory/lib/retired.py" || len(changes.KeptModified) != 1 || changes.KeptModified[0] != "memory/lib/edited.py" {
		t.Fatalf("changes = %#v, want retired.py removed and edited.py kept", changes)
	}
	left, err := filepath.Glob(filepath.Join(root, "memory", "lib", "*"))
	if err != nil || len(left) != 2 {
		t.Fatalf("left on disk: %v, %v; want edited.py and mine.py", left, err)
	}
}
