package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

func noteCmd(dir string, args ...string) error {
	_, err := testutil.ExecuteCommand(NewRootCmd(), append(append([]string{"note"}, args...), "--dir", dir)...)
	return err
}

// appliesToRealm returns a directory with entity TST: TST-001 in state,
// holding applies_to note TST-001/01 and rationale note TST-001/02. The notes
// are added while the rule is Draft, then the state is set.
func appliesToRealm(t *testing.T, state string) string {
	t.Helper()
	dir := t.TempDir()
	setupEntityFile(t, dir, "TST", makeRule("TST-001", "D", "Rule", "github:alice"))
	for _, args := range [][]string{
		{"add", "TST-001", "--type", "applies_to", "--body", "src/**/*.go", "--added-by", "github:alice"},
		{"add", "TST-001", "--type", "rationale", "--body", "Because.", "--added-by", "github:alice"},
	} {
		if err := noteCmd(dir, args...); err != nil {
			t.Fatalf("note %v: %v", args, err)
		}
	}
	if state != "D" {
		path := filepath.Join(dir, "TST.json")
		data := readBytes(t, path)
		if !strings.Contains(data, `"state": "D"`) {
			t.Fatalf("no Draft state in %s", data)
		}
		writeFile(t, dir, "TST.json", strings.Replace(data, `"state": "D"`, `"state": "`+state+`"`, 1))
	}
	return dir
}

func TestNoteAppliesToRefusals(t *testing.T) {
	tests := []struct {
		name  string
		state string
		args  []string
		want  string
	}{
		{"second applies_to", "D", []string{"add", "TST-001", "--type", "applies_to", "--body", "docs/**", "--added-by", "github:alice"}, "RL052"},
		{"retype to a second applies_to", "D", []string{"update", "TST-001/02", "--type", "applies_to"}, "RL052"},
		{"add after Draft", "P", []string{"add", "TST-001", "--type", "applies_to", "--body", "docs/**", "--added-by", "github:alice"}, "RD036"},
		{"change after Draft", "P", []string{"update", "TST-001/01", "--body", "docs/**"}, "RD036"},
		{"retype from applies_to after Draft", "P", []string{"update", "TST-001/01", "--type", "clarification"}, "RD036"},
		{"retype to applies_to after Draft", "P", []string{"update", "TST-001/02", "--type", "applies_to"}, "RD036"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := appliesToRealm(t, tt.state)
			before := readBytes(t, filepath.Join(dir, "TST.json"))
			err := noteCmd(dir, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %s", err, tt.want)
			}
			if after := readBytes(t, filepath.Join(dir, "TST.json")); after != before {
				t.Error("the entity file changed on a refused note change")
			}
		})
	}
}

func TestNoteAppliesToAllowedWhileDraft(t *testing.T) {
	dir := appliesToRealm(t, "D")
	if err := noteCmd(dir, "update", "TST-001/01", "--body", "docs/**"); err != nil {
		t.Fatalf("changing the applies_to note of a Draft rule: %v", err)
	}
	if err := noteCmd(dir, "update", "TST-001/01", "--type", "clarification"); err != nil {
		t.Fatalf("retyping the applies_to note of a Draft rule: %v", err)
	}
	if err := noteCmd(dir, "update", "TST-001/02", "--type", "applies_to"); err != nil {
		t.Fatalf("retyping a note to applies_to once the rule has none: %v", err)
	}
}

// A note of another type is still added and changed after Draft.
func TestNoteOtherTypesAfterDraft(t *testing.T) {
	dir := appliesToRealm(t, "P")
	if err := noteCmd(dir, "update", "TST-001/02", "--body", "Because, reworded."); err != nil {
		t.Fatalf("changing a rationale note: %v", err)
	}
	if err := noteCmd(dir, "add", "TST-001", "--type", "clarification", "--body", "Also this.", "--added-by", "github:alice"); err != nil {
		t.Fatalf("adding a clarification note: %v", err)
	}
}
