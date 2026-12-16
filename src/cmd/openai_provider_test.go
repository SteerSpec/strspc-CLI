package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/openai"
)

// init --provider openai names its key and its default model.
func TestInitProviderOpenAI(t *testing.T) {
	dir := t.TempDir()
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "init", dir, "--provider", "openai"); err != nil {
		t.Fatal(err)
	}
	cfg := readBytes(t, filepath.Join(dir, ".strspc", "config.yaml"))
	for _, want := range []string{"provider: openai", "requires " + openai.EnvAPIKey, "# model: " + openai.DefaultModel} {
		testutil.AssertContains(t, cfg, want)
	}
	assertFailOnConfigRules(t, dir)
}

// check builds openai through the real factory: with no key it is
// unavailable, exit 3, as claude is.
func TestCheckOpenAIWithoutKey(t *testing.T) {
	t.Setenv(openai.EnvAPIKey, "")
	dir, diff := setupCheckProject(t, "openai", []string{"I"})
	orig := newEvalProvider
	t.Cleanup(func() { newEvalProvider = orig })
	newEvalProvider = buildEvalProvider
	_, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitUnavailable)
	testutil.AssertContains(t, err.Error(), openai.EnvAPIKey)
}

// doctor checks OPENAI_API_KEY for an openai config, never printing it.
func TestDoctorOpenAIKey(t *testing.T) {
	h := fakeDoctorHost(t)
	dir := writeDoctorProject(t, "evaluator:\n  provider: openai\n")
	report, _ := runDoctorJSON(t, dir)
	assertDoctorStatus(t, report, "config.provider", "", doctorPass)
	c := assertDoctorStatus(t, report, "credentials.provider", "", doctorWarn)
	testutil.AssertContains(t, c.Message, openai.EnvAPIKey+" is not set")

	h.env[openai.EnvAPIKey] = "sk-openai-secret"
	out, err := testutil.ExecuteCommand(NewRootCmd(), "doctor", dir, "--json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	testutil.AssertNotContains(t, out, "sk-openai-secret")
	report, _ = runDoctorJSON(t, dir)
	assertDoctorStatus(t, report, "credentials.provider", "", doctorPass)
}

// ci init --provider openai writes an openai config and passes its key,
// which SteerSpec/.github's strspc-check.yml accepts from v1.9.0: with the
// default --workflow-ref there is no caveat; a provider that isn't an AI one
// is refused.
func TestCIInitProviderOpenAI(t *testing.T) {
	dir := t.TempDir()
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer", "--provider", "OpenAI")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Add an "+openai.EnvAPIKey+" repository secret")
	testutil.AssertNotContains(t, out, "accepts the "+openai.EnvAPIKey)
	wf := readBytes(t, filepath.Join(dir, ".github", "workflows", reusableCheck))
	testutil.AssertContains(t, wf, openai.EnvAPIKey+": ${{ secrets."+openai.EnvAPIKey+" }}")
	testutil.AssertNotContains(t, wf, "ANTHROPIC_API_KEY")
	testutil.AssertContains(t, readBytes(t, filepath.Join(dir, ".strspc", "config.yaml")), "provider: openai")

	for _, bad := range []string{"static-only", "ollama", "gpt9"} {
		_, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", t.TempDir(), "--kind", "consumer", "--provider", bad)
		if err == nil || !strings.Contains(err.Error(), "unknown --provider") {
			t.Errorf("--provider %s: got %v, want a refusal", bad, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".strspc")); err != nil {
		t.Error(err)
	}
}

// ci init --provider openai warns only for a --workflow-ref that is a
// release tag older than v1.9.0; v1 follows the latest v1 release, and a
// branch or a commit isn't checked.
func TestCIInitOpenAIWorkflowRef(t *testing.T) {
	for ref, warn := range map[string]bool{
		"v1":      false,
		"v1.9.0":  false,
		"v1.10.0": false,
		"v1.8.0":  true,
		"v1.8":    true,
		"v2":      false,
		"0123456789abcdef0123456789abcdef01234567": false,
	} {
		t.Run(ref, func(t *testing.T) {
			out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", t.TempDir(), "--kind", "consumer", "--provider", "openai", "--workflow-ref", ref)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got := strings.Contains(out, "accepts the "+openai.EnvAPIKey+" secret from v1.9.0"); got != warn {
				t.Errorf("warned = %v, want %v:\n%s", got, warn, out)
			}
		})
	}
	if workflowRefBelow("v1.8.0", "x") || workflowRefBelow("v99999999999999999999.0", "1.9.0") {
		t.Error("an unparsable version counted as older")
	}
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", t.TempDir(), "--kind", "consumer", "--workflow-ref", "v1.8.0")
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertNotContains(t, out, "accepts the ")
}

// rule verify --dry-run gives no request or cost estimate for openai, and
// says so; the sizes stay.
func TestRuleVerifyDryRunOpenAINoEstimate(t *testing.T) {
	dir := setupVerifyRepo(t, "openai")
	out, err := runVerifyCmd(t, "TST-001", "--project", dir, "--dry-run", "--format", "json")
	assertExit(t, err, exitOK)
	vo := decodeVerify(t, out)
	est := vo.Estimate
	if est.Files != 4 || est.EstRequests != 0 || est.EstParts != 0 || !strings.Contains(est.NoEstimate, "openai") {
		t.Errorf("estimate = %+v", est)
	}
	human, err := runVerifyCmd(t, "TST-001", "--project", dir, "--dry-run")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, human, "Estimate: none, no request or cost estimate for openai")
	testutil.AssertNotContains(t, human, "rule group(s): at most")
}

func TestProviderHelpMarksOpenAIExperimental(t *testing.T) {
	for _, args := range [][]string{{"check", "--help"}, {"init", "--help"}, {"ci", "init", "--help"}, {"rule", "verify", "--help"}} {
		out, err := testutil.ExecuteCommand(NewRootCmd(), args...)
		if err != nil {
			t.Fatal(err)
		}
		testutil.AssertContains(t, out, "openai is experimental")
	}
}
