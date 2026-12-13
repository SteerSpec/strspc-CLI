package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
	if strings.Contains(wf, ciKeySecret(defaultEvalProvider)) {
		t.Errorf("--gated workflow passes %s:\n%s", ciKeySecret(defaultEvalProvider), wf)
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
	testutil.AssertContains(t, keyed, ciKeySecret(defaultEvalProvider)+": ${{ secrets."+ciKeySecret(defaultEvalProvider)+" }}")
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
	if strings.Contains(got, ciKeySecret(defaultEvalProvider)) {
		t.Errorf("ci update added the key:\n%s", got)
	}
}

// A key line deleted by hand isn't a gated workflow: without the note, ci
// update refuses the file, and so it does with the note but a key too.
func TestCIUpdateRefusesHandKeyless(t *testing.T) {
	dir := ciInitRepo(t, false)
	editWorkflow(t, dir, "strspc-check.yml", ciKeyBlock(ciKeySecret(defaultEvalProvider), false), "")
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir); err == nil {
		t.Error("ci update rewrote a check workflow whose key was deleted by hand")
	}

	dir = ciInitRepo(t, false, "--gated")
	editWorkflow(t, dir, "strspc-check.yml", gatedKeyNotice, gatedKeyNotice+"      "+ciKeySecret(defaultEvalProvider)+": ${{ secrets."+ciKeySecret(defaultEvalProvider)+" }}\n")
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

// ci gate reports a check caller that passes a key as a problem: the gate
// evaluates the same pull request.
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
		got := strings.Contains(strings.Join(p.problems, "\n"), "billed, twice")
		if got != wantNote {
			t.Errorf("gated=%v: double-billing problem = %v, want %v; problems: %q", gated, got, wantNote, p.problems)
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
	if strings.Contains(strings.Join(p.problems, "\n"), "billed, twice") {
		t.Errorf("problem without a check job: %q", p.problems)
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
	if !strings.Contains(strings.Join(p.problems, "\n"), "billed, twice") {
		t.Errorf("no double-billing problem for secrets: inherit; problems: %q", p.problems)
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

// --force keeps a workflow ci init --gated wrote keyless; only --gated=false
// puts the key back, and a keyed workflow stays keyed.
func TestCIInitForceKeepsGated(t *testing.T) {
	keyed := func(t *testing.T, dir string) bool {
		t.Helper()
		data := readFile(t, filepath.Join(dir, ".github", "workflows", "strspc-check.yml"))
		return strings.Contains(data, "secrets."+ciKeySecret(defaultEvalProvider))
	}
	dir := ciInitRepo(t, false, "--gated")
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer", "--force")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if keyed(t, dir) {
		t.Error("--force put the key back in a gated workflow")
	}
	testutil.AssertContains(t, out, "Kept the check workflow keyless")
	testutil.AssertContains(t, out, "--gated=false")

	out, err = testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer", "--force", "--gated=false")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !keyed(t, dir) {
		t.Error("--gated=false --force didn't put the key back")
	}
	if strings.Contains(out, "Kept the check workflow keyless") {
		t.Error("printed the kept line with --gated=false")
	}

	// A keyed workflow stays keyed.
	dir = ciInitRepo(t, false)
	out, err = testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer", "--force")
	if err != nil || !keyed(t, dir) || strings.Contains(out, "Kept the check workflow keyless") {
		t.Errorf("a keyed workflow: keyed %v, err %v\n%s", keyed(t, dir), err, out)
	}

	// The note alone, with a key still passed, isn't a gated workflow.
	dir = ciInitRepo(t, false, "--gated")
	path := filepath.Join(dir, ".github", "workflows", "strspc-check.yml")
	data := readFile(t, path)
	data = strings.Replace(data, gatedKeyNotice, gatedKeyNotice+"      "+ciKeySecret(defaultEvalProvider)+": ${{ secrets."+ciKeySecret(defaultEvalProvider)+" }}\n", 1)
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if gated, err := isGatedCheckWorkflow(dir); err != nil || gated {
		t.Errorf("note plus key: gated %v, err %v", gated, err)
	}
}

// The existing check workflow is read inside the repository only: a link on
// the way is refused, as the write would be.
func TestCIInitForceGatedRefusesLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	outside := ciInitRepo(t, false, "--gated")
	dir := t.TempDir()
	writeConfig(t, dir)
	if err := os.MkdirAll(filepath.Join(dir, ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, ".github", "workflows"), filepath.Join(dir, ".github", "workflows")); err != nil {
		t.Fatal(err)
	}
	if _, err := isGatedCheckWorkflow(dir); err == nil {
		t.Error("read the workflow through a link out of the repository")
	}
	if gated, err := isGatedCheckWorkflow(t.TempDir()); err != nil || gated {
		t.Errorf("no workflow: gated %v, err %v", gated, err)
	}
	if gated, err := isGatedCheckWorkflow(filepath.Join(t.TempDir(), "nope")); err != nil || gated {
		t.Errorf("no directory: gated %v, err %v", gated, err)
	}
}

// ci gate --check fails on a keyed check caller while the gate's check job
// runs, and passes on a gated one; --apply sets the variables, then fails.
func TestCIGateCheckKeyedCaller(t *testing.T) {
	for gated, wantFail := range map[bool]bool{false: true, true: false} {
		var flags []string
		if gated {
			flags = []string{"--gated"}
		}
		dir := ciInitRepo(t, false, flags...)
		f := &fakeVarsAPI{vars: map[string]string{"STRSPC_LINT": "false"}, branches: []string{"main"}}
		startFakeVarsAPI(t, f)
		out, err := runGate(t, dir, "--check")
		if wantFail {
			if err == nil || exitCodeOf(err) != exitViolations {
				t.Fatalf("keyed: want exit 1, got %v\n%s", err, out)
			}
			testutil.AssertContains(t, out, "contradiction: ")
			testutil.AssertContains(t, out, "--gated --force")
		} else if err != nil {
			t.Fatalf("gated: %v\n%s", err, out)
		}

		f.vars = map[string]string{}
		out, err = runGate(t, dir, "--apply")
		if wantFail {
			if err == nil || exitCodeOf(err) != exitViolations || f.vars["STRSPC_LINT"] != "false" {
				t.Errorf("keyed --apply: err %v, vars %v\n%s", err, f.vars, out)
			}
		} else if err != nil {
			t.Errorf("gated --apply: %v\n%s", err, out)
		}

		out, err = testutil.ExecuteCommand(NewRootCmd(), "ci", "gate", dir, "--repo", "acme/app")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "contradiction: ") != wantFail {
			t.Errorf("gated=%v, print mode:\n%s", gated, out)
		}
	}
}

// The existing check workflow is read only when it is a regular file, and no
// more than maxWorkflowFile of it: a FIFO or an oversized file is refused, so
// ci init --force can neither block nor read without bound.
func TestCIInitForceGatedReadsBounded(t *testing.T) {
	wfPath := func(dir string) string { return filepath.Join(dir, ".github", "workflows", "strspc-check.yml") }

	dir := ciInitRepo(t, false, "--gated")
	big := readFile(t, wfPath(dir)) + "# " + strings.Repeat("x", maxWorkflowFile) + "\n"
	if err := os.WriteFile(wfPath(dir), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := isGatedCheckWorkflow(dir); !errors.Is(err, errUnreadableWorkflow) {
		t.Errorf("oversized: err = %v", err)
	}
	_, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer", "--force")
	if err == nil || !strings.Contains(err.Error(), "reading the existing check workflow") {
		t.Errorf("ci init --force on an oversized workflow: %v", err)
	}

	if runtime.GOOS == "windows" {
		return // no FIFOs
	}
	dir = ciInitRepo(t, false, "--gated")
	if err := os.Remove(wfPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := syscallMkfifo(wfPath(dir)); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if _, err := isGatedCheckWorkflow(dir); !errors.Is(err, errNotRegularWorkflow) {
		t.Errorf("FIFO: err = %v", err)
	}
}

// withTimeout runs f, failing the test if it doesn't return in time: a FIFO
// must be refused, not waited on.
func withTimeout(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s hung on a FIFO", what)
	}
}

// A FIFO where ci init --force would write is refused at once, whatever
// --gated says: it isn't opened for a blocking write nor truncated.
func TestCIInitForceRefusesFIFODestination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no FIFOs on Windows")
	}
	for _, flags := range [][]string{{"--gated"}, {"--gated=false"}, nil} {
		dir := ciInitRepo(t, false, "--gated")
		wf := filepath.Join(dir, ".github", "workflows", "strspc-check.yml")
		if err := os.Remove(wf); err != nil {
			t.Fatal(err)
		}
		if err := syscallMkfifo(wf); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
		var err error
		withTimeout(t, "ci init --force "+strings.Join(flags, " "), func() {
			_, err = testutil.ExecuteCommand(NewRootCmd(), append([]string{"ci", "init", dir, "--kind", "consumer", "--force"}, flags...)...)
		})
		if !errors.Is(err, errNotRegularWorkflow) {
			t.Errorf("%v: err = %v, want errNotRegularWorkflow", flags, err)
		}
		if fi, lerr := os.Lstat(wf); lerr != nil || fi.Mode()&os.ModeNamedPipe == 0 {
			t.Errorf("%v: the FIFO was replaced: %v %v", flags, fi, lerr)
		}
	}
}

// The shared workflow reader judges the opened handle: a FIFO is refused at
// once, a regular file is read, and ci update skips a FIFO without hanging.
func TestReadWorkflowFIFO(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no FIFOs on Windows")
	}
	dir := ciInitRepo(t, false)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if _, err := readWorkflowFile(root, workflowsDir+"/strspc-check.yml"); err != nil {
		t.Fatalf("a regular workflow: %v", err)
	}
	wf := filepath.Join(dir, ".github", "workflows", "strspc-check.yml")
	if err := os.Remove(wf); err != nil {
		t.Fatal(err)
	}
	if err := syscallMkfifo(wf); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	withTimeout(t, "readWorkflowFile", func() {
		_, err = readWorkflowFile(root, workflowsDir+"/strspc-check.yml")
	})
	if !errors.Is(err, errNotRegularWorkflow) {
		t.Errorf("FIFO: err = %v", err)
	}
	withTimeout(t, "ci update", func() {
		_, _ = testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir)
	})
}

// A forced write over a regular file replaces its content, shorter or not.
func TestWriteCIFileForceTruncates(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := os.WriteFile(filepath.Join(dir, "w.yml"), []byte(strings.Repeat("old\n", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeCIFile(root, "w.yml", "new\n", true); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "w.yml")); got != "new\n" {
		t.Errorf("content = %q", got)
	}
	if err := writeCIFile(root, "w.yml", "x", false); err == nil {
		t.Error("an existing file was overwritten without force")
	}
}
