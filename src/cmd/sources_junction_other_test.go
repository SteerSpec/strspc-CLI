//go:build !windows

package cmd

import "testing"

// makeJunction is Windows only.
func makeJunction(t *testing.T, _, _ string) {
	t.Helper()
	t.Skip("junctions are a Windows feature")
}
