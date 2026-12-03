package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// ci init --gated writes a check workflow that passes no API key, with the
// note that says the strspc-required gate evaluates instead.
func TestCIInitGated(t *testing.T) {
	dir := t.TempDir()
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer", "--gated")
	if err != nil {
		t.Fatalf("ci init --gated: %v\n%s", err, out)
	}
	wf := readFile(t, filepath.Join(dir, filepath.FromSlash(checkWF)))
	if strings.Contains(wf, ciKeySecret()) {
		t.Errorf("--gated workflow passes %s:\n%s", ciKeySecret(), wf)
	}
	for _, want := range []string{gatedKeyNotice, "STRSPC_GITHUB_TOKEN: ${{ secrets.STRSPC_GITHUB_TOKEN }}", "pull_request:"} {
		testutil.AssertContains(t, wf, want)
	}
	testutil.AssertContains(t, out, "passes no API key")
	if strings.Contains(out, "repository secret to enable AI evaluation") {
		t.Errorf("--gated still asks for the key secret:\n%s", out)
	}

	// Without --gated the key is passed, as before.
	keyed := readFile(t, filepath.Join(ciInitRepo(t, false), filepath.FromSlash(checkWF)))
	testutil.AssertContains(t, keyed, ciKeySecret()+": ${{ secrets."+ciKeySecret()+" }}")
	if strings.Contains(keyed, gatedKeyNotice) {
		t.Error("a keyed workflow carries the gated note")
	}
}

// --gated is about the check workflow; a realm repository's lint workflow
// passes no key either way.
func TestCIInitGatedRealm(t *testing.T) {
	a := readFile(t, filepath.Join(ciInitRepo(t, true), filepath.FromSlash(lintWF)))
	b := readFile(t, filepath.Join(ciInitRepo(t, true, "--gated"), filepath.FromSlash(lintWF)))
	if a != b {
		t.Errorf("--gated changed the lint workflow:\n%s\nwant:\n%s", b, a)
	}
}

// ci update reads a gated workflow back as one ci init wrote, and keeps it
// keyless: it never adds a secret.
func TestCIUpdateKeepsGatedKeyless(t *testing.T) {
	dir := ciInitRepo(t, false, "--gated")
	path := filepath.Join(dir, filepath.FromSlash(checkWF))
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir, "--check"); err != nil {
		t.Fatalf("ci update --check on a fresh gated workflow: %v\n%s", err, out)
	}
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir, "--cli-version", "1.48.0"); err != nil {
		t.Fatalf("ci update: %v\n%s", err, out)
	}
	got := readFile(t, path)
	testutil.AssertContains(t, got, "cli-version: 1.48.0")
	testutil.AssertContains(t, got, gatedKeyNotice)
	if strings.Contains(got, ciKeySecret()) {
		t.Errorf("ci update added the key:\n%s", got)
	}
}

// A key line deleted by hand isn't a gated workflow: without the note, ci
// update refuses the file, and so it does with the note but a key too.
func TestCIUpdateRefusesHandKeyless(t *testing.T) {
	dir := ciInitRepo(t, false)
	editWorkflow(t, dir, "strspc-check.yml", ciKeyBlock(ciKeySecret()), "")
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir); err == nil {
		t.Error("ci update rewrote a check workflow whose key was deleted by hand")
	}

	dir = ciInitRepo(t, false, "--gated")
	editWorkflow(t, dir, "strspc-check.yml", gatedKeyNotice, gatedKeyNotice+"      "+ciKeySecret()+": ${{ secrets."+ciKeySecret()+" }}\n")
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir); err == nil {
		t.Error("ci update rewrote a gated workflow that passes a key")
	}
}

func TestCIInputsOfKeys(t *testing.T) {
	wf := &ciWorkflow{Reusable: reusableCheck, Ref: "v1", Branch: "main", Secrets: []string{"A_KEY", "B_KEY", "STRSPC_GITHUB_TOKEN"}}
	if _, err := ciInputsOf(wf); err == nil || !strings.Contains(err.Error(), "2 API key secrets") {
		t.Errorf("two keys: err = %v", err)
	}
	wf.Secrets = []string{"STRSPC_GITHUB_TOKEN"}
	in, err := ciInputsOf(wf)
	if err != nil || in.KeyEnv != "" {
		t.Errorf("no key: in = %+v, err = %v", in, err)
	}
}

// doctor reports a gated check workflow as keyless on purpose, and points
// at ci gate, not at ci init --force, which would put the key back.
func TestDoctorCIGated(t *testing.T) {
	fakeDoctorHost(t)
	report, _ := runDoctorJSON(t, ciInitRepo(t, false, "--gated"))
	c := assertDoctorStatus(t, report, "ci.secret", checkWF, doctorInfo)
	testutil.AssertContains(t, c.Message, "strspc-required gate")
	for _, id := range []string{"ci.workflow", "ci.notice"} {
		assertDoctorStatus(t, report, id, "", doctorPass)
	}
}

// ci gate notes a check caller that passes a key: the gate evaluates the
// same pull request.
func TestDeriveGateNotesKeyedCheck(t *testing.T) {
	for gated, wantNote := range map[bool]bool{false: true, true: false} {
		var flags []string
		if gated {
			flags = []string{"--gated"}
		}
		dir := ciInitRepo(t, false, flags...)
		p, err := deriveGate(context.Background(), dir, branches("main"), "")
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(strings.Join(p.notes, "\n"), "billed, twice")
		if got != wantNote {
			t.Errorf("gated=%v: double-billing note = %v, want %v; notes: %q", gated, got, wantNote, p.notes)
		}
	}

	// No .strspc/config.yaml: the gate's check job is off, so no note.
	dir := t.TempDir()
	writeWorkflow(t, dir, "ci.yml", "jobs:\n  check:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    secrets:\n      ANTHROPIC_API_KEY: x\n")
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := deriveGate(context.Background(), dir, branches("main"), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(p.notes, "\n"), "billed, twice") {
		t.Errorf("note without a check job: %q", p.notes)
	}
}

// secrets: inherit passes the key too, and must not hide the caller: its
// inputs still count, and the note is still printed.
func TestDeriveGateSecretsInherit(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir)
	writeWorkflow(t, dir, "ci.yml", "jobs:\n  check:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n"+
		"    with:\n      cli-version: 1.48.0\n    secrets: inherit\n")
	p, err := deriveGate(context.Background(), dir, branches("main"), "")
	if err != nil {
		t.Fatal(err)
	}
	if set, _ := wantsOf(t, p); set["STRSPC_CLI_VERSION"] != "1.48.0" {
		t.Errorf("the inherit caller's inputs were dropped: set = %v", set)
	}
	if !strings.Contains(strings.Join(p.notes, "\n"), "billed, twice") {
		t.Errorf("no double-billing note for secrets: inherit; notes: %q", p.notes)
	}
}

func TestCallerSecrets(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{map[string]any{"B": 1, "A": 2}, "A,B"},
		{"inherit", "inherit"},
		{"other", ""},
		{nil, ""},
	} {
		if got := strings.Join(callerSecrets(c.in), ","); got != c.want {
			t.Errorf("callerSecrets(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}
