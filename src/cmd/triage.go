package cmd

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/ruleeval/jev"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/triage"
)

// triageConfig is evaluator.triage in .strspc/config.yaml (SPCFGTRIAGE): a
// cheap evaluator strspc-manager puts in front of the provider (SPEC §8.3).
type triageConfig struct {
	Provider string `yaml:"provider"`
	Model    string `yaml:"model"`
	// Threshold is nil when absent: the manager's default then applies
	// (triage.DefaultThreshold). An explicit 0 is valid.
	Threshold *float64 `yaml:"threshold"`
}

// triageProviderJev is the only triage provider strspc-manager knows.
const triageProviderJev = "jev"

// jevInputUSDPerMTok is Jev's price for a million input tokens, for rule
// verify --dry-run's estimate. strspc-manager doesn't export one.
const jevInputUSDPerMTok = 0.042

// errTriageWithoutProvider refuses evaluator.triage with a static-only
// evaluator.provider: there is no evaluator to put it in front of, and the
// configuration would run without it unnoticed.
var errTriageWithoutProvider = errors.New("evaluator.triage needs an AI evaluator.provider, not a static-only one")

// jevModelRe matches a versioned Jev model ID, as strspc-manager requires.
var jevModelRe = regexp.MustCompile(`^jev-\d+\.\d+\.\d+$`)

// options returns t as strspc-manager takes it, nil for no triage. The key
// comes from JEV_API_KEY, else TYPESAFE_API_KEY: core's triage object has no
// key field.
func (t *triageConfig) options() *providers.TriageOptions {
	if t == nil {
		return nil
	}
	return &providers.TriageOptions{Provider: strings.TrimSpace(t.Provider), Model: strings.TrimSpace(t.Model), Threshold: t.Threshold}
}

// threshold returns the threshold triage clears rules under.
func (t *triageConfig) threshold() float64 {
	if t.Threshold == nil {
		return triage.DefaultThreshold
	}
	return *t.Threshold
}

// checkTriage refuses an evaluator.triage strspc-manager would refuse, before
// any key is looked for, so that a configuration error exits 2 rather than
// hiding behind a missing key (exit 3): an unknown triage provider, a
// static-only evaluator.provider (named provider), or a threshold outside
// [0, 1). Core's schema allows 1, which strspc-manager refuses: it would
// clear almost every rule.
func checkTriage(t *triageConfig, provider string) error {
	if t == nil {
		return nil
	}
	name := strings.ToLower(strings.TrimSpace(t.Provider))
	if err := rejectControlChars("evaluator.triage.provider", name); err != nil {
		return err
	}
	if name != triageProviderJev {
		return fmt.Errorf("evaluator.triage.provider %q is not a known triage provider (%s): %w", t.Provider, triageProviderJev, providers.ErrUnknownProvider)
	}
	if !providers.HasEvaluator(provider) {
		return fmt.Errorf("%w (evaluator.provider %q)", errTriageWithoutProvider, printableText(provider))
	}
	if err := rejectControlChars("evaluator.triage.model", t.Model); err != nil {
		return err
	}
	if m := strings.TrimSpace(t.Model); m != "" && !jevModelRe.MatchString(m) {
		return fmt.Errorf("evaluator.triage.model %q is not a versioned Jev model ID such as %s", printableText(m), jev.DefaultModel)
	}
	if v := t.threshold(); math.IsNaN(v) || v < 0 || v >= 1 {
		return fmt.Errorf("evaluator.triage.threshold %s is not in [0, 1): 1 would clear almost every rule", strconv.FormatFloat(v, 'g', -1, 64))
	}
	return nil
}

// describe names the triage evaluator for output: provider, model and
// threshold.
func (t *triageConfig) describe() string {
	model := strings.TrimSpace(t.Model)
	if model == "" {
		model = jev.DefaultModel
	}
	return fmt.Sprintf("%s (%s, threshold %s)", strings.ToLower(strings.TrimSpace(t.Provider)), model, strconv.FormatFloat(t.threshold(), 'g', -1, 64))
}
