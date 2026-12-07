// Package e2e holds SeasAGI's end-to-end black-box cases: build and launch real processes, then drive and assert only through public HTTP contracts.
package e2e

import (
	"os"
	"testing"

	"seasagi/e2etest/harness"
)

// TestMain clears the in-process binary build cache after all cases finish so nothing lingers in /tmp.
func TestMain(m *testing.M) {
	code := m.Run()
	harness.CleanupBinCache()
	os.Exit(code)
}
