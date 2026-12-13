package cmd

import (
	"strings"
	"testing"
)

// A bad flag prints the error alone, never cobra's usage block, on the root
// command and its subcommands alike (CMD-002); the exit code is unchanged.
func TestBadFlagPrintsNoUsage(t *testing.T) {
	for _, args := range [][]string{
		{"--bogus"},
		{"realm", "--bogus"},
		{"version", "--bogus"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr, err := executeSplit(args...)
			if err == nil {
				t.Fatal("a bad flag was accepted")
			}
			if got := err.Error(); got != "unknown flag: --bogus" || strings.Contains(got, "\n") {
				t.Errorf("error = %q, want the one line \"unknown flag: --bogus\"", got)
			}
			if out := stdout + stderr; out != "" {
				t.Errorf("printed besides the error (Execute prints that):\n%s", out)
			}
			assertExit(t, err, exitViolations)
		})
	}
}
