package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// ciInitRepo runs strspc ci init in a fresh directory, a realm repository when
// realm is set, with extra flags, and returns the directory.
func ciInitRepo(t *testing.T, realm bool, flags ...string) string {
	t.Helper()
	dir := t.TempDir()
	if realm {
		writeRealmRepo(t, dir)
	}
	if out, err := testutil.ExecuteCommand(NewRootCmd(), append([]string{"ci", "init", dir}, flags...)...); err != nil {
		t.Fatalf("ci init: %v\n%s", err, out)
	}
	return dir
}

// editWorkflow replaces old with repl in the workflow file name of dir.
func editWorkflow(t *testing.T, dir, name, old, repl string) {
	t.Helper()
	path := filepath.Join(dir, ".github", "workflows", name)
	data := readFile(t, path)
	if !strings.Contains(data, old) {
		t.Fatalf("%s holds no %q", name, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(data, old, repl, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	lintWF  = ".github/workflows/strspc-lint.yml"
	checkWF = ".github/workflows/strspc-check.yml"
)

// A realm repository whose only workflow is the strspc-lint.yml ci init
// writes passes the CI checks; so does a consumer with its strspc-check.yml.
func TestDoctorCICurrentWorkflows(t *testing.T) {
	fakeDoctorHost(t)
	report, _ := runDoctorJSON(t, ciInitRepo(t, true))
	c := assertDoctorStatus(t, report, "project.ci", "", doctorPass)
	testutil.AssertContains(t, c.Message, "strspc-lint.yml")
	for _, id := range []string{"ci.workflow", "ci.pin", "ci.ref", "ci.notice", "ci.path"} {
		assertDoctorStatus(t, report, id, "", doctorPass)
	}
	assertDoctorStatus(t, report, "ci.secret", "", doctorSkip)
	assertDoctorStatus(t, report, "ci.protected-paths", "", doctorSkip)

	report, _ = runDoctorJSON(t, ciInitRepo(t, false))
	for _, id := range []string{"project.ci", "ci.workflow", "ci.pin", "ci.ref", "ci.notice", "ci.secret"} {
		assertDoctorStatus(t, report, id, "", doctorPass)
	}
	assertDoctorStatus(t, report, "ci.path", "", doctorSkip)
}

// Without a workflow ci init writes, the workflow check says which to add
// and the others are skipped.
func TestDoctorCINoWorkflow(t *testing.T) {
	fakeDoctorHost(t)
	dir := t.TempDir()
	writeRealmRepo(t, dir)
	report, _ := runDoctorJSON(t, dir)
	c := assertDoctorStatus(t, report, "ci.workflow", "", doctorInfo)
	testutil.AssertContains(t, c.Message, "no workflow strspc ci init wrote calls strspc-lint.yml, for a realm repository")
	if c.Remedy != "strspc ci init" {
		t.Errorf("remedy = %q", c.Remedy)
	}
	// The pin is read in every workflow, so with none it passes.
	assertDoctorStatus(t, report, "ci.pin", "", doctorPass)
	for _, id := range []string{"ci.ref", "ci.notice", "ci.path", "ci.secret"} {
		assertDoctorStatus(t, report, id, "", doctorSkip)
	}
	c = assertDoctorStatus(t, report, "project.ci", "", doctorInfo)
	if c.Remedy != "strspc ci init" {
		t.Errorf("project.ci remedy = %q", c.Remedy)
	}
}

// A realm repository with only a consumer's workflow is told to write its own.
func TestDoctorCIOtherKind(t *testing.T) {
	fakeDoctorHost(t)
	dir := ciInitRepo(t, false)
	writeRealmRepo(t, dir)
	report, _ := runDoctorJSON(t, dir)
	c := assertDoctorStatus(t, report, "ci.workflow", "", doctorWarn)
	testutil.AssertContains(t, c.Message, "for a consumer repository, but this is a realm repository")
	if c.Remedy != "strspc ci init --kind realm, then delete "+checkWF {
		t.Errorf("remedy = %q", c.Remedy)
	}
}

// A cli-version older than the running binary is a warning naming the
// command that moves it; the same version, latest or a development build
// are not.
func TestDoctorCIPin(t *testing.T) {
	h := fakeDoctorHost(t)
	report, err := runDoctorJSON(t, ciInitRepo(t, true, "--cli-version", "1.0.0"))
	assertExit(t, err, exitOK) // a warning, not a failure
	c := assertDoctorStatus(t, report, "ci.pin", lintWF, doctorWarn)
	testutil.AssertContains(t, c.Message, "cli-version 1.0.0 is older than this strspc, 1.2.3")
	if c.Remedy != "strspc ci update --cli-version 1.2.3" {
		t.Errorf("remedy = %q", c.Remedy)
	}
	for _, v := range []string{"1.2.3", "latest"} {
		report, _ = runDoctorJSON(t, ciInitRepo(t, true, "--cli-version", v))
		assertDoctorStatus(t, report, "ci.pin", "", doctorPass)
	}
	h.version = "dev"
	report, _ = runDoctorJSON(t, ciInitRepo(t, true, "--cli-version", "1.0.0"))
	assertDoctorStatus(t, report, "ci.pin", "", doctorSkip)
	h.version = "not-a-version"
	report, _ = runDoctorJSON(t, ciInitRepo(t, true, "--cli-version", "1.0.0"))
	assertDoctorStatus(t, report, "ci.pin", "", doctorSkip)
}

// A generated workflow that drifted from what ci init writes now is a
// warning, fixed by strspc ci update.
func TestDoctorCIStaleWorkflow(t *testing.T) {
	fakeDoctorHost(t)
	cases := []struct {
		id, file, old, repl, want, remedy string
		realm                             bool
	}{
		{"ci.ref", lintWF, "strspc-lint.yml@" + ciWorkflowRef, "strspc-lint.yml@main", "calls strspc-lint.yml@main", ciUpdateRemedy + " --workflow-ref " + ciWorkflowRef, true},
		{"ci.notice", lintWF, prHeadNotice, "", "has no notice", ciUpdateRemedy, true},
		{"ci.notice", checkWF, prHeadNotice, "", "has no notice", ciUpdateRemedy, false},
		{"ci.path", lintWF, "path: rules/", "path: other/", "passes path other/, which holds no realm.json", ciUpdateRemedy + " --rules-path rules/", true},
		{"ci.secret", checkWF, ciKeySecret(defaultEvalProvider) + ": ${{ secrets." + ciKeySecret(defaultEvalProvider) + " }}", "OTHER_KEY: ${{ secrets.OTHER_KEY }}", "passes OTHER_KEY, STRSPC_GITHUB_TOKEN, not " + ciKeySecret(defaultEvalProvider), "strspc ci init --force (ci update keeps the secrets a workflow passes)", false},
	}
	for _, tc := range cases {
		t.Run(tc.id+" "+tc.file, func(t *testing.T) {
			dir := ciInitRepo(t, tc.realm)
			editWorkflow(t, dir, filepath.Base(tc.file), tc.old, tc.repl)
			report, _ := runDoctorJSON(t, dir)
			c := assertDoctorStatus(t, report, tc.id, tc.file, doctorWarn)
			testutil.AssertContains(t, c.Message, tc.want)
			if c.Remedy != tc.remedy {
				t.Errorf("remedy = %q, want %q", c.Remedy, tc.remedy)
			}
		})
	}
}

// The secret check is skipped for a provider that takes no key.
func TestDoctorCISecretNullProvider(t *testing.T) {
	fakeDoctorHost(t)
	dir := ciInitRepo(t, false)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: null\n")
	report, _ := runDoctorJSON(t, dir)
	assertDoctorStatus(t, report, "ci.secret", "", doctorSkip)
}

// A strspc-pr-review caller must protect .github/workflows/**.
func TestDoctorCIProtectedPaths(t *testing.T) {
	fakeDoctorHost(t)
	const caller = "jobs:\n  approve:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: SteerSpec/strspc-pr-review@v1\n"
	for _, tc := range []struct {
		name, with, status string
	}{
		{"missing", "", doctorWarn},
		{"not covering", "        with:\n          protected-paths: 'rules/**,.strspc/**'\n", doctorWarn},
		{"an expression", "        with:\n          protected-paths: ${{ vars.PROTECTED }}\n", doctorInfo},
		{"covering", "        with:\n          protected-paths: 'rules/**, .github/workflows/**'\n", doctorPass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := ciInitRepo(t, true)
			writeWorkflow(t, dir, "auto-approve.yml", caller+tc.with)
			report, _ := runDoctorJSON(t, dir)
			subject := ".github/workflows/auto-approve.yml"
			if tc.status == doctorPass {
				subject = ""
			}
			c := assertDoctorStatus(t, report, "ci.protected-paths", subject, tc.status)
			if tc.status == doctorWarn && c.Remedy != "add .github/workflows/** to protected-paths in .github/workflows/auto-approve.yml" {
				t.Errorf("remedy = %q", c.Remedy)
			}
		})
	}
}

func TestParseCIWorkflow(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []ciFile
		want  ciWorkflow
	}{
		{"realm", ciFiles(ciKindRealm, defaultEvalProvider, "rules/", defaultCoreSource, "v1", "develop", "1.40.0", true, false, nil), ciWorkflow{
			Path: lintWF, Reusable: reusableLint, Kind: ciKindRealm, Ref: "v1", CLIVersion: "1.40.0",
			RealmPath: "rules/", Branch: "develop", Notice: true,
		}},
		{"consumer", ciFiles(ciKindConsumer, defaultEvalProvider, "rules/", defaultCoreSource, "v2", "main", "", false, false, nil), ciWorkflow{
			Path: checkWF, Reusable: reusableCheck, Kind: ciKindConsumer, Ref: "v2", Branch: "main",
			Secrets: []string{ciKeySecret(defaultEvalProvider), "STRSPC_GITHUB_TOKEN"}, Notice: true,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got *ciWorkflow
			for _, f := range tc.files {
				if strings.HasPrefix(filepath.ToSlash(f.path), ".github/") {
					wf, err := parseCIWorkflow(filepath.ToSlash(f.path), []byte(f.content))
					if err != nil || wf == nil {
						t.Fatalf("%s: %v, %v", f.path, wf, err)
					}
					if got == nil {
						got = wf
					}
				}
			}
			slices.Sort(tc.want.Secrets)
			if got.Path != tc.want.Path || got.Reusable != tc.want.Reusable || got.Kind != tc.want.Kind || got.Ref != tc.want.Ref ||
				got.CLIVersion != tc.want.CLIVersion || got.RealmPath != tc.want.RealmPath || got.Branch != tc.want.Branch ||
				!slices.Equal(got.Secrets, tc.want.Secrets) || got.Notice != tc.want.Notice {
				t.Errorf("got %+v, want %+v", *got, tc.want)
			}
		})
	}

	// The deps bump workflow is a realm's too, and gates no pull request.
	files := ciFiles(ciKindRealm, defaultEvalProvider, "rules/", defaultCoreSource, "v1", "main", "", true, false, nil)
	wf, err := parseCIWorkflow(".github/workflows/strspc-deps-bump.yml", []byte(files[1].content))
	if err != nil || wf == nil || wf.Reusable != reusableDepsBump || wf.Kind != ciKindRealm || wf.Notice {
		t.Errorf("deps bump: %+v, %v", wf, err)
	}
	if wf, err := parseCIWorkflow("x.yml", []byte("jobs: [\n")); err == nil || wf != nil {
		t.Errorf("not YAML: %+v, %v", wf, err)
	}
	for _, other := range []string{
		"name: x\n",
		"jobs:\n  a:\n    uses: SteerSpec/.github/.github/workflows/other.yml@v1\n",
		"jobs:\n  a:\n    uses: someone/else/.github/workflows/strspc-check.yml@v1\n",
		"jobs:\n  - not a mapping\n",
	} {
		if wf, err := parseCIWorkflow("x.yml", []byte(other)); err != nil || wf != nil {
			t.Errorf("%q: %+v, %v", other, wf, err)
		}
	}
	// A .yaml reusable workflow, CRLF line endings.
	wf, err = parseCIWorkflow(checkWF, []byte(strings.ReplaceAll("name: strspc check\n\n"+prHeadNotice+
		"jobs:\n  check:\n    uses: steerspec/.GITHUB/.github/workflows/strspc-check.yaml@v1\n", "\n", "\r\n")))
	if err != nil || wf == nil || wf.Reusable != reusableCheck || !wf.Notice || wf.Branch != "" {
		t.Errorf("yaml and CRLF: %+v, %v", wf, err)
	}
	// What ci init doesn't write, though it calls the same reusable workflow:
	// another file, name:, job ID or set of jobs, or a job that doesn't decode.
	const job = "    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n"
	for desc, tc := range map[string]struct{ path, body string }{
		"another file":   {".github/workflows/ci.yml", "name: strspc check\njobs:\n  check:\n" + job},
		"another name":   {checkWF, "name: CI\njobs:\n  check:\n" + job},
		"another job ID": {checkWF, "name: strspc check\njobs:\n  verify:\n" + job},
		"another job":    {checkWF, "name: strspc check\njobs:\n  check:\n" + job + "  extra:\n    runs-on: x\n"},
		"bad job":        {checkWF, "name: strspc check\njobs:\n  check: 7\n"},
	} {
		if wf, err := parseCIWorkflow(tc.path, []byte(tc.body)); err != nil || wf != nil {
			t.Errorf("%s: %+v, %v", desc, wf, err)
		}
	}
}

func TestCoversWorkflows(t *testing.T) {
	for v, want := range map[string]bool{
		".github/workflows/**":           true,
		"rules/**, .github/**":           true,
		"/.github/workflows/**":          true,
		"**":                             true,
		"rules/**":                       false,
		".github/workflows/*.yml":        false,
		".github/workflows/strspc-*.yml": false,
		".github/work**":                 false,
		"":                               false,
	} {
		if got := coversWorkflows(v); got != want {
			t.Errorf("coversWorkflows(%q) = %v, want %v", v, got, want)
		}
	}
}

// A job that calls strspc-pr-review as a reusable workflow is a caller too.
func TestPRReviewCallersJob(t *testing.T) {
	dir := t.TempDir()
	writeWorkflow(t, dir, "a.yml", "jobs:\n  a:\n    uses: SteerSpec/strspc-pr-review/.github/workflows/x.yml@v1\n    with:\n      protected-paths: '**'\n")
	writeWorkflow(t, dir, "b.yml", "jobs: [\n")
	got := prReviewCallers(dir)
	if len(got) != 1 || got[0].Path != ".github/workflows/a.yml" || got[0].ProtectedPaths != "**" {
		t.Errorf("callers = %+v", got)
	}
}

// A hand-written workflow that calls a reusable workflow is the repository's
// own: it isn't one ci init wrote, so the ci checks leave it alone, while
// project.ci still counts it as CI.
func TestDoctorCIHandWrittenWorkflow(t *testing.T) {
	fakeDoctorHost(t)
	const handWritten = "jobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@main\n    with:\n      path: rules/\n"
	for name, body := range map[string]string{
		"another file name": "name: strspc lint\n" + handWritten,
		"another name:":     "name: CI\n" + handWritten,
		"no name:":          handWritten,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeRealmRepo(t, dir)
			file := "ci.yml"
			if name != "another file name" {
				file = "strspc-lint.yml"
			}
			writeWorkflow(t, dir, file, body)
			report, _ := runDoctorJSON(t, dir)
			assertDoctorStatus(t, report, "project.ci", "", doctorPass)
			assertDoctorStatus(t, report, "ci.workflow", "", doctorInfo)
			// The pin check reads this file too, and finds no pin.
			assertDoctorStatus(t, report, "ci.pin", "", doctorPass)
			for _, id := range []string{"ci.ref", "ci.notice", "ci.path", "ci.secret"} {
				assertDoctorStatus(t, report, id, "", doctorSkip)
			}
		})
	}
}

// A realm workflow whose custom path went stale reports the path, not a
// wrong kind: without the realm.json the kind can't be told.
func TestDoctorCIStaleCustomRulesPath(t *testing.T) {
	fakeDoctorHost(t)
	dir := t.TempDir()
	writeRefsFile(t, dir, "specs/realm.json", "{}")
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--rules-path", "specs/"); err != nil {
		t.Fatalf("ci init: %v\n%s", err, out)
	}
	report, _ := runDoctorJSON(t, dir)
	assertDoctorStatus(t, report, "ci.workflow", "", doctorPass)
	assertDoctorStatus(t, report, "ci.path", "", doctorPass)

	if err := os.Rename(filepath.Join(dir, "specs"), filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	report, _ = runDoctorJSON(t, dir)
	c := assertDoctorStatus(t, report, "ci.workflow", "", doctorSkip)
	testutil.AssertContains(t, c.Message, "see ci.path")
	assertDoctorStatus(t, report, "ci.path", lintWF, doctorWarn)
}

// A prerelease or a build with metadata isn't a version ci init can pin.
func TestDoctorCIPinPrerelease(t *testing.T) {
	h := fakeDoctorHost(t)
	for _, v := range []string{"v1.2.3-rc.1", "1.2.3+build.5"} {
		h.version = v
		report, _ := runDoctorJSON(t, ciInitRepo(t, true, "--cli-version", "1.0.0"))
		assertDoctorStatus(t, report, "ci.pin", "", doctorSkip)
	}
}

// An unknown provider isn't a keyless one: its key can't be told.
func TestDoctorCISecretUnknownProvider(t *testing.T) {
	fakeDoctorHost(t)
	dir := ciInitRepo(t, false)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: nosuch\n")
	report, _ := runDoctorJSON(t, dir)
	c := assertDoctorStatus(t, report, "ci.secret", "", doctorSkip)
	testutil.AssertContains(t, c.Message, "names no known provider")
}

// A realm path the workflow passes is looked up inside the repository only:
// one leaving it, by .. or through a link, holds no realm.json.
func TestHasRealmManifestStaysInRepository(t *testing.T) {
	outside := t.TempDir()
	writeRefsFile(t, outside, "realm.json", "{}")
	dir := t.TempDir()
	writeRefsFile(t, dir, "rules/realm.json", "{}")
	if !hasRealmManifest(dir, "rules/") {
		t.Error("rules/ holds a realm.json")
	}
	rel, err := filepath.Rel(dir, outside)
	if err != nil {
		t.Fatal(err)
	}
	if hasRealmManifest(dir, filepath.ToSlash(rel)) || hasRealmManifest(dir, "../x") || hasRealmManifest(dir, outside) {
		t.Error("a path leaving the repository holds no realm.json")
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	if hasRealmManifest(dir, "link/") {
		t.Error("a link leaving the repository holds no realm.json")
	}
}

// The pin is checked in hand-written workflows too: ci.pin warns about an
// old cli-version a job passes to SteerSpec/.github's strspc workflows, or an
// old version a setup-strspc step installs, and names the edit that fixes
// it. A current pin, latest and an expression are not flagged, and no other
// ci check reads the file.
func TestDoctorCIPinHandWritten(t *testing.T) {
	fakeDoctorHost(t)
	const ci = ".github/workflows/ci.yml"
	for _, tc := range []struct {
		name, body, input string
		warn              bool
	}{
		{"old reusable pin", "jobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@main\n    with:\n      cli-version: 1.0.0\n", "cli-version", true},
		{"old check pin, .yaml", "jobs:\n  c:\n    uses: steerspec/.github/.github/workflows/strspc-check.yaml@v1\n    with:\n      cli-version: \"1.1.0\"\n", "cli-version", true},
		{"old pin, upper-case file", "jobs:\n  c:\n    uses: SteerSpec/.github/.github/workflows/STRSPC-CHECK.YAML@v1\n    with:\n      cli-version: 1.1.0\n", "cli-version", true},
		{"a prerelease pin", "jobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@main\n    with:\n      cli-version: 1.0.0-rc.1\n", "", false},
		{"a pin with build metadata", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1\n        with:\n          version: 1.0.0+build.1\n", "", false},
		{"cli-version with v", "jobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@main\n    with:\n      cli-version: v1.0.0\n", "", false},
		{"old action pin", "jobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1.36.0\n        with:\n          version: \"1.0.0\"\n", "version", true},
		{"old action pin with v", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1\n        with:\n          version: v1.0.0\n", "version", true},
		{"current pin", "jobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@main\n    with:\n      cli-version: 1.2.3\n", "", false},
		{"latest", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1\n        with:\n          version: latest\n", "", false},
		{"an expression", "jobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@main\n    with:\n      cli-version: ${{ vars.STRSPC }}\n", "", false},
		{"another workflow", "jobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/other.yml@main\n    with:\n      cli-version: 1.0.0\n", "", false},
		{"another action", "jobs:\n  a:\n    steps:\n      - uses: someone/setup-strspc@v1\n        with:\n          version: 1.0.0\n", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeRealmRepo(t, dir)
			writeWorkflow(t, dir, "ci.yml", tc.body)
			report, _ := runDoctorJSON(t, dir)
			if !tc.warn {
				assertDoctorStatus(t, report, "ci.pin", "", doctorPass)
				return
			}
			c := assertDoctorStatus(t, report, "ci.pin", ci, doctorWarn)
			testutil.AssertContains(t, c.Message, ci+": "+tc.input+" ")
			testutil.AssertContains(t, c.Message, "is older than this strspc, 1.2.3")
			if want := "set " + tc.input + " to 1.2.3 in " + ci; c.Remedy != want {
				t.Errorf("remedy = %q, want %q", c.Remedy, want)
			}
			for _, id := range []string{"ci.ref", "ci.notice", "ci.path", "ci.secret"} {
				assertDoctorStatus(t, report, id, "", doctorSkip)
			}
		})
	}
}

// A pin in a file ci init wrote keeps the ci update remedy, even beside a
// hand-written workflow with its own old pin.
func TestDoctorCIPinGeneratedAndHandWritten(t *testing.T) {
	fakeDoctorHost(t)
	dir := ciInitRepo(t, true, "--cli-version", "1.0.0")
	writeWorkflow(t, dir, "ci.yml", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1\n        with:\n          version: 1.1.0\n")
	report, _ := runDoctorJSON(t, dir)
	if c := assertDoctorStatus(t, report, "ci.pin", lintWF, doctorWarn); c.Remedy != "strspc ci update --cli-version 1.2.3" {
		t.Errorf("generated remedy = %q", c.Remedy)
	}
	if c := assertDoctorStatus(t, report, "ci.pin", ".github/workflows/ci.yml", doctorWarn); c.Remedy != "set version to 1.2.3 in .github/workflows/ci.yml" {
		t.Errorf("hand-written remedy = %q", c.Remedy)
	}
}

// A pin is printed safely: a control character in it can't reach the terminal.
func TestDoctorCIPinPrintable(t *testing.T) {
	fakeDoctorHost(t)
	dir := t.TempDir()
	writeWorkflow(t, dir, "ci.yml", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-CLI/.github/actions/setup-strspc@v1\n        with:\n          version: \"1.0.0\"\n")
	pins := cliPins(dir)
	if len(pins) != 1 || pins[0].Version != "1.0.0" || pins[0].Input != "version" {
		t.Fatalf("pins = %+v", pins)
	}
	if got := printableText("1.0.0\x1b[31m"); strings.ContainsRune(got, 0x1b) {
		t.Errorf("printableText kept the escape: %q", got)
	}
	writeWorkflow(t, dir, "broken.yml", "jobs: [\n")
	if n := len(cliPins(dir)); n != 1 {
		t.Errorf("%d pins, want the broken file left out", n)
	}
}
