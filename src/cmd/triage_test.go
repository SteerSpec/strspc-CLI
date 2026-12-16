package cmd

import (
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/jev"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"
)

func ptr(f float64) *float64 { return &f }

func TestCheckTriage(t *testing.T) {
	cases := map[string]struct {
		t        *triageConfig
		provider string
		want     error  // errors.Is
		wantText string // in the message
	}{
		"none":                       {nil, "claude", nil, ""},
		"jev, defaults":              {&triageConfig{Provider: "jev"}, "claude", nil, ""},
		"jev, upper case":            {&triageConfig{Provider: " JEV "}, "claude", nil, ""},
		"threshold 0":                {&triageConfig{Provider: "jev", Threshold: ptr(0)}, "claude", nil, ""},
		"threshold 0.2, model":       {&triageConfig{Provider: "jev", Model: "jev-1.14.0", Threshold: ptr(0.2)}, "claude", nil, ""},
		"unknown triage provider":    {&triageConfig{Provider: "gpt"}, "claude", providers.ErrUnknownProvider, `evaluator.triage.provider "gpt"`},
		"static-only, any case":      {&triageConfig{Provider: "jev"}, " STATIC-ONLY ", errTriageWithoutProvider, ""},
		"absent provider":            {&triageConfig{Provider: "jev"}, "", errTriageWithoutProvider, ""},
		"static-only provider":       {&triageConfig{Provider: "jev"}, "static-only", errTriageWithoutProvider, ""},
		"threshold 1":                {&triageConfig{Provider: "jev", Threshold: ptr(1)}, "claude", nil, "threshold 1 is not in [0, 1)"},
		"negative threshold":         {&triageConfig{Provider: "jev", Threshold: ptr(-0.1)}, "claude", nil, "threshold -0.1 is not in [0, 1)"},
		"NaN threshold":              {&triageConfig{Provider: "jev", Threshold: ptr(math.NaN())}, "claude", nil, "threshold NaN"},
		"unversioned model":          {&triageConfig{Provider: "jev", Model: "jev-latest"}, "claude", nil, "not a versioned Jev model ID"},
		"unknown before static, too": {&triageConfig{Provider: "gpt"}, "null", providers.ErrUnknownProvider, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := checkTriage(tc.t, tc.provider)
			switch {
			case tc.want == nil && tc.wantText == "":
				if err != nil {
					t.Errorf("err = %v, want none", err)
				}
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Errorf("err = %v, want %v", err, tc.want)
			case err == nil || !strings.Contains(err.Error(), tc.wantText):
				t.Errorf("err = %v, want it to contain %q", err, tc.wantText)
			}
		})
	}
}

// triageConfigYAML is a check config with evaluator.triage set to triage
// (YAML under triage:, "" for no triage) and provider.
func triageConfigYAML(provider, triage string) string {
	cfg := "rules:\n  - source: ./rules/\n    scope: global\nevaluator:\n  provider: " + provider + "\n"
	if triage != "" {
		cfg += "  triage:\n" + triage
	}
	return cfg + "fail_on: [I]\n"
}

// check passes evaluator.triage to strspc-manager as providers.Options.Triage,
// nil when the key is absent, the threshold as a pointer (nil for the
// default, an explicit 0 kept).
func TestCheckPassesTriageOptions(t *testing.T) {
	cases := map[string]struct {
		triage string
		want   *providers.TriageOptions
	}{
		"absent":            {"", nil},
		"defaults":          {"    provider: jev\n", &providers.TriageOptions{Provider: "jev"}},
		"model, threshold":  {"    provider: jev\n    model: jev-1.14.0\n    threshold: 0.1\n", &providers.TriageOptions{Provider: "jev", Model: "jev-1.14.0", Threshold: ptr(0.1)}},
		"explicit 0 stands": {"    provider: jev\n    threshold: 0\n", &providers.TriageOptions{Provider: "jev", Threshold: ptr(0)}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			allowAnyConfig(t)
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			writeRawCheckConfig(t, dir, triageConfigYAML("claude", tc.triage))
			got := stubEvalProvider(t, &stubProvider{}, nil)
			_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
			assertExit(t, err, exitOK)
			switch {
			case tc.want == nil:
				if got.Triage != nil {
					t.Errorf("Triage = %+v, want nil", got.Triage)
				}
			case got.Triage == nil:
				t.Fatalf("Triage = nil, want %+v", tc.want)
			default:
				g, w := *got.Triage, *tc.want
				if g.Provider != w.Provider || g.Model != w.Model || (g.Threshold == nil) != (w.Threshold == nil) ||
					(g.Threshold != nil && *g.Threshold != *w.Threshold) || g.APIKey != "" {
					t.Errorf("Triage = %+v (threshold %v), want %+v (threshold %v)", g, g.Threshold, w, w.Threshold)
				}
			}
		})
	}
}

// A triage configuration strspc-manager would refuse exits 2, before any key
// is looked for; --static-only skips triage with the rest of AI evaluation.
func TestCheckRefusesBadTriage(t *testing.T) {
	cases := map[string]struct{ provider, triage, want string }{
		"static provider":  {"null", "    provider: jev\n", "evaluator.triage needs an AI evaluator.provider"},
		"unknown provider": {"claude", "    provider: gpt\n", `evaluator.triage.provider "gpt" is not a known triage provider`},
		"threshold 1":      {"claude", "    provider: jev\n    threshold: 1\n", "threshold 1 is not in [0, 1)"},
		"threshold < 0":    {"claude", "    provider: jev\n    threshold: -0.5\n", "threshold -0.5 is not in [0, 1)"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			allowAnyConfig(t)
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			cfg := triageConfigYAML(tc.provider, tc.triage)
			if tc.provider == "null" {
				cfg = strings.TrimSuffix(cfg, "fail_on: [I]\n") // SPCFGFAIL-004 would refuse it first
			}
			writeRawCheckConfig(t, dir, cfg)
			stubEvalProvider(t, &stubProvider{}, nil)
			_, err := runCheckCmd(t, dir, "--diff-file", diff)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), tc.want)
		})
	}

	t.Run("--static-only", func(t *testing.T) {
		allowAnyConfig(t)
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		writeRawCheckConfig(t, dir, triageConfigYAML("claude", "    provider: gpt\n"))
		_, err := runCheckCmd(t, dir, "--diff-file", diff, "--static-only")
		assertExit(t, err, exitOK)
	})
}

// With evaluator.triage set and no Jev key, strspc-manager's real provider
// constructor reports ErrUnavailable, and the run stops with exit 3, as for a
// missing Anthropic key: the shared workflow's key detection relies on it.
func TestCheckMissingJevKeyExits3(t *testing.T) {
	allowAnyConfig(t)
	t.Setenv("ANTHROPIC_API_KEY", "sk-test-not-used")
	t.Setenv(jev.EnvAPIKey, "")
	t.Setenv(jev.EnvAPIKeyFallback, "")
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	writeRawCheckConfig(t, dir, triageConfigYAML("claude", "    provider: jev\n"))
	out, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitUnavailable)
	testutil.AssertContains(t, err.Error(), jev.EnvAPIKey)
	if strings.Contains(out, "RE00") {
		t.Errorf("rules were evaluated:\n%s", out)
	}
}

func TestDoctorTriage(t *testing.T) {
	t.Run("valid, no key", func(t *testing.T) {
		h := fakeDoctorHost(t)
		h.env["ANTHROPIC_API_KEY"] = "sk-x"
		dir := writeDoctorProject(t, "evaluator:\n  provider: claude\n  triage:\n    provider: jev\n")
		report, _ := runDoctorJSON(t, dir)
		c := assertDoctorStatus(t, report, "config.triage", "", doctorPass)
		testutil.AssertContains(t, c.Message, "jev (jev-1.14.0, threshold 0.05)")
		assertDoctorStatus(t, report, "credentials.triage", "", doctorWarn)

		h.env[jev.EnvAPIKeyFallback] = "ts-secret-value"
		out, _ := testutil.ExecuteCommand(NewRootCmd(), "doctor", dir, "--json")
		testutil.AssertNotContains(t, out, "ts-secret-value")
		report, _ = runDoctorJSON(t, dir)
		c = assertDoctorStatus(t, report, "credentials.triage", "", doctorPass)
		testutil.AssertContains(t, c.Message, jev.EnvAPIKeyFallback+" is set")

		h.env[jev.EnvAPIKey] = "jev-secret-value"
		report, _ = runDoctorJSON(t, dir)
		c = assertDoctorStatus(t, report, "credentials.triage", "", doctorPass)
		testutil.AssertContains(t, c.Message, jev.EnvAPIKey+" is set")
	})
	for name, tc := range map[string]struct{ config, want string }{
		"static provider": {"evaluator:\n  provider: null\n  triage:\n    provider: jev\n", "needs an AI evaluator.provider"},
		"threshold 1":     {"evaluator:\n  provider: claude\n  triage:\n    provider: jev\n    threshold: 1\n", "threshold 1 is not in [0, 1)"},
		"unknown":         {"evaluator:\n  provider: claude\n  triage:\n    provider: gpt\n", "not a known triage provider"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeDoctorHost(t)
			report, _ := runDoctorJSON(t, writeDoctorProject(t, tc.config))
			c := assertDoctorStatus(t, report, "config.triage", "", doctorFail)
			testutil.AssertContains(t, c.Message, tc.want)
		})
	}
	t.Run("no triage, no row", func(t *testing.T) {
		fakeDoctorHost(t)
		report, _ := runDoctorJSON(t, writeDoctorProject(t, "evaluator:\n  provider: claude\n"))
		for _, r := range report.Checks {
			if strings.HasSuffix(r.ID, ".triage") {
				t.Errorf("row %s without evaluator.triage", r.ID)
			}
		}
	})
}

// ci init --force over a config with evaluator.triage keeps it, and the check
// workflow passes the Jev key beside the provider's; --gated passes none.
// ci update reads both shapes back.
func TestCIInitKeepsTriage(t *testing.T) {
	allowAnyConfig(t) // the test schema predates core 1.31.0's evaluator.triage
	for _, gated := range []bool{false, true} {
		dir := t.TempDir()
		writeFile(t, dir, ".strspc/config.yaml", triageConfigYAML("claude", "    provider: jev\n    threshold: 0.1\n"))
		args := []string{"ci", "init", dir, "--kind", "consumer", "--force"}
		if gated {
			args = append(args, "--gated")
		}
		if out, err := testutil.ExecuteCommand(NewRootCmd(), args...); err != nil {
			t.Fatalf("ci init %v: %v\n%s", args, err, out)
		}
		cfg := readFile(t, filepath.Join(dir, ".strspc", "config.yaml"))
		testutil.AssertContains(t, cfg, "  triage:")
		testutil.AssertContains(t, cfg, "    threshold: 0.1")
		assertFailOnConfigRules(t, dir)
		wf := readFile(t, filepath.Join(dir, ".github", "workflows", "strspc-check.yml"))
		if gated {
			testutil.AssertNotContains(t, wf, jev.EnvAPIKey)
		} else {
			testutil.AssertContains(t, wf, "JEV_API_KEY: ${{ secrets.JEV_API_KEY }}")
			testutil.AssertContains(t, wf, ciKeySecret(defaultEvalProvider))
		}
		if out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir, "--check"); err != nil {
			t.Errorf("gated=%v: ci update --check on a fresh workflow: %v\n%s", gated, err, out)
		}
	}

	t.Run("no triage, no Jev key", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer"); err != nil {
			t.Fatal(err)
		}
		testutil.AssertNotContains(t, readFile(t, filepath.Join(dir, ".github", "workflows", "strspc-check.yml")), jev.EnvAPIKey)
	})
	for name, tc := range map[string]struct{ config, want string }{
		"an unknown triage provider": {triageConfigYAML("claude", "    provider: gpt\n"), "not a known triage provider"},
		// The existing provider decides, not the one ci init writes.
		"triage with a static provider": {strings.TrimSuffix(triageConfigYAML("null", "    provider: jev\n"), "fail_on: [I]\n"), "needs an AI evaluator.provider"},
		"a config that doesn't parse":   {"evaluator: [\n", "doesn't parse"},
	} {
		t.Run(name+" is refused", func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, ".strspc/config.yaml", tc.config)
			_, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer", "--force")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
	t.Run("without --force, the existing file is refused first", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, ".strspc/config.yaml", triageConfigYAML("claude", "    provider: gpt\n"))
		_, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir, "--kind", "consumer")
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Errorf("err = %v, want the existing file refused", err)
		}
	})
}

// rule verify --dry-run adds Jev's input cost, apart from the provider's.
func TestVerifyDryRunTriageEstimate(t *testing.T) {
	allowAnyConfig(t)
	dir := setupVerifyRepo(t, "claude")
	writeRawCheckConfig(t, dir, triageConfigYAML("claude", "    provider: jev\n"))
	stubEvalProvider(t, &stubProvider{}, nil)

	out, err := runVerifyCmd(t, "TST-001", "--project", dir, "--dry-run", "--format", "json")
	assertExit(t, err, exitOK)
	var vo struct {
		Estimate verifyEstimate `json:"estimate"`
	}
	if jerr := json.Unmarshal([]byte(out), &vo); jerr != nil {
		t.Fatalf("invalid JSON: %v\n%s", jerr, out)
	}
	e := vo.Estimate
	wantTokens := (e.Bytes + jev.BytesPerToken - 1) / jev.BytesPerToken * max(e.RuleGroups, 1)
	if e.Triage == "" || e.EstTriageInputTokens != wantTokens || e.EstTriageCostUSD <= 0 {
		t.Errorf("estimate = %+v, want triage with %d input tokens", e, wantTokens)
	}
	if got, want := e.EstTriageCostUSD, float64(wantTokens)*jevInputUSDPerMTok/1e6; math.Abs(got-want) > 1e-12 {
		t.Errorf("triage cost = %v, want %v", got, want)
	}

	human, err := runVerifyCmd(t, "TST-001", "--project", dir, "--dry-run")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, human, "Triage: jev (jev-1.14.0, threshold 0.05)")

	// Without triage the estimate has none.
	writeRawCheckConfig(t, dir, triageConfigYAML("claude", ""))
	human, err = runVerifyCmd(t, "TST-001", "--project", dir, "--dry-run")
	assertExit(t, err, exitOK)
	testutil.AssertNotContains(t, human, "Triage:")
}

// A dry run judges evaluator.triage as the real run does: refused with exit
// 2, and counted in the estimate only when it would run. rule verify has no
// --static-only; --provider null is its way to a static provider.
func TestVerifyDryRunJudgesTriage(t *testing.T) {
	for name, tc := range map[string]struct {
		provider, triage string
		args             []string
		wantExit         int
		wantTriage       bool
	}{
		"null provider":   {"null", "    provider: jev\n", nil, exitConfig, false},
		"unknown triage":  {"claude", "    provider: gpt\n", nil, exitConfig, false},
		"threshold 1":     {"claude", "    provider: jev\n    threshold: 1\n", nil, exitConfig, false},
		"--provider null": {"claude", "    provider: jev\n", []string{"--provider", "null"}, exitConfig, false},
		"valid":           {"claude", "    provider: jev\n", nil, exitOK, true},
	} {
		t.Run(name, func(t *testing.T) {
			allowAnyConfig(t)
			dir := setupVerifyRepo(t, "claude")
			cfg := triageConfigYAML(tc.provider, tc.triage)
			if tc.provider == "null" {
				cfg = strings.TrimSuffix(cfg, "fail_on: [I]\n") // SPCFGFAIL-004 would refuse it first
			}
			writeRawCheckConfig(t, dir, cfg)
			stubEvalProvider(t, &stubProvider{}, nil)
			out, err := runVerifyCmd(t, append([]string{"TST-001", "--project", dir, "--dry-run"}, tc.args...)...)
			assertExit(t, err, tc.wantExit)
			if got := strings.Contains(out, "Triage:"); got != tc.wantTriage {
				t.Errorf("Triage line %v, want %v\n%s", got, tc.wantTriage, out)
			}
		})
	}
}

// rule verify --dry-run judges the provider name as a real run does (SPCFG-014):
// static and "null" exit 2, while claude with no key still estimates.
func TestVerifyDryRunJudgesProviderName(t *testing.T) {
	for name, tc := range map[string]struct {
		provider string
		wantExit int
	}{
		"static":         {"static", exitConfig},
		"string null":    {`"null"`, exitConfig},
		"claude, no key": {"claude", exitOK},
	} {
		t.Run(name, func(t *testing.T) {
			allowAnyConfig(t)
			t.Setenv("ANTHROPIC_API_KEY", "")
			dir := setupVerifyRepo(t, "claude")
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: global\nevaluator:\n  provider: "+tc.provider+"\n")
			out, err := runVerifyCmd(t, "TST-001", "--project", dir, "--dry-run")
			assertExit(t, err, tc.wantExit)
			if tc.wantExit == exitConfig {
				testutil.AssertContains(t, err.Error(), "for no evaluator, write static-only or leave provider null (SPCFG-014)")
			} else {
				testutil.AssertContains(t, out, "Estimate:")
			}
		})
	}
}
