// SPDX-License-Identifier: MIT

package newspaper

import (
	"os"
	"testing"
)

// TestMain points the user cache directory (where sources remember the
// article URLs they returned) at a temporary one, so test runs neither
// read nor change the real one: test servers reuse ports, and a URL an
// earlier run remembered would be skipped as already seen.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "newspaper-test-cache-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XDG_CACHE_HOME", dir) // Linux and BSDs
	_ = os.Setenv("LocalAppData", dir)   // Windows
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
