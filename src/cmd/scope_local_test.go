package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
)

// The rules of a local source are not applicable, without a request, to a
// diff that changes nothing under the source's directory (SPCFGSRC-005). A
// rule in fail_on decided so is judged: check adds no RE002 for it, and
// -v counts it.
func TestCheckLocalSourceOutOfScope(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: claude\n  effort: low\nfail_on: [I]\n")
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{"TST-001": violatedResponse("would be wrong")}}
	stubEvalProvider(t, p, nil)

	out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--verbose")
	assertExit(t, err, exitOK)
	if p.callCount() != 0 {
		t.Errorf("the provider was called %d time(s), want none", p.callCount())
	}
	if strings.Contains(out, "RE002") || strings.Contains(out, "RE001") {
		t.Errorf("out-of-scope rules reported:\n%s", out)
	}
	testutil.AssertContains(t, out, "not applicable by scope")
	testutil.AssertContains(t, out, "provider calls 0")
}

// rule verify records a rule its source's scope leaves out of the file set
// as not_applicable, not unknown, and so doesn't fail.
func TestRuleVerifyLocalSourceOutOfScope(t *testing.T) {
	dir := setupVerifyRepo(t, "claude")
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: claude\n  effort: low\nfail_on: [I]\n")
	stub := &batchStubProvider{stubProvider: stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": violatedResponse("would be wrong"),
	}}}
	stubEvalProvider(t, stub, nil)

	// --path src leaves rules/, the local source's directory, out of the file set.
	out, err := runVerifyCmd(t, "TST-001", "TST-002", "--project", dir, "--path", "src", "--format", "json")
	assertExit(t, err, exitOK)
	vo := decodeVerify(t, out)
	for id, v := range verdictsOf(&vo) {
		if v != verifyNotApplicable {
			t.Errorf("%s: %s, want %s", id, v, verifyNotApplicable)
		}
	}
	if len(vo.Rules) != 2 || stub.callCount() != 0 {
		t.Errorf("rules %+v, %d call(s); want two, judged without the provider", vo.Rules, stub.callCount())
	}
}

// Outside any git repository, a sibling dependency source of a project's
// realm resolves: the per-realm source root is passed to the manager.
func TestCheckSiblingDependencyOutsideGit(t *testing.T) {
	dir := t.TempDir()
	writeRealmManifest(t, filepath.Join(dir, "rules"), "dev.app",
		`{"realm_id": "dev.lib", "version": "1.0.0", "source": "../lib/"}`)
	lib := filepath.Join(dir, "lib")
	writeRealmManifest(t, lib, "dev.lib")
	writeInheritEntity(t, lib, "ACCT", "", inheritRule{id: "ACCT-001", state: "P"})
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: null\n")
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		t.Fatal("the project must be outside git")
	}

	out, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitOK)
	if strings.Contains(out, "RR030") {
		t.Errorf("the sibling source was refused:\n%s", out)
	}
}

// The root passed to the manager is the CLI's: a source outside it still gets
// RR030 from the manager.
func TestManagerSourceRootStillRefusesOutside(t *testing.T) {
	root := t.TempDir()
	setHome(t, root)
	rules := filepath.Join(root, "project", "rules")
	writeRealmManifest(t, rules, "dev.app", `{"realm_id": "dev.lib", "version": "1.0.0", "source": "../../elsewhere/"}`)
	writeRealmManifest(t, filepath.Join(root, "elsewhere"), "dev.lib")
	rf, err := entity.LoadRealm(filepath.Join(rules, "realm.json"))
	if err != nil {
		t.Fatal(err)
	}
	if opts := managerSourceRoot(rules, ""); len(opts) != 1 {
		t.Fatalf("options = %d, want the source root", len(opts))
	}
	res := resolveValidatedRealm(context.Background(), rules, rf, false)
	found := false
	for _, d := range res.Diagnostics {
		if d.Code == "RR030" && d.Severity == result.Error {
			found = true
		}
	}
	if !found {
		t.Errorf("diagnostics = %+v, want RR030", res.Diagnostics)
	}

	// In a repository the manager's default applies: no option is passed.
	makeRepo(t, filepath.Join(root, "project"))
	if opts := managerSourceRoot(rules, ""); opts != nil {
		t.Errorf("options in a repository = %d, want none", len(opts))
	}
}
