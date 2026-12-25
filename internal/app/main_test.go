package app

import (
	"os"
	"path/filepath"
	"testing"
)

// No test may install into or read the real scheduler, or reach the settings of
// an installed Ouroboros, which is detected by its settings file.
func TestMain(m *testing.M) {
	os.Setenv("OUROBOROS_APP_ROOT", filepath.Join(os.TempDir(), "tackroom-test", "ouroboros"))
	installPeriodicSync = func(cronOptions) error { return nil }
	readPeriodicSync = func() (*cronJob, bool) { return nil, false }
	os.Exit(m.Run())
}
