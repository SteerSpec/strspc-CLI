package cmd

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/claude"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/openai"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"
)

// evalProvider describes an AI evaluator provider: everything the CLI says
// or decides about one outside strspc-manager, which builds it. Adding a
// provider once the manager ships it means adding a row to evalProviders.
type evalProvider struct {
	// name is what evaluator.provider and --provider take.
	name string
	// keyEnv is the environment variable holding the API key; "" when the
	// provider takes none.
	keyEnv string
	// defaultModel is the model called when evaluator.model is unset, as
	// the config init writes documents it. Rows not yet available leave it
	// empty until strspc-manager ships them with one;
	// TestEvalProviderRowsComplete refuses an available row without it.
	defaultModel string
	// takesEffort reports whether the provider has a reasoning-effort
	// setting. Setting evaluator.effort for one that hasn't is an error.
	takesEffort bool
	// available reports whether strspc-manager implements the provider yet.
	available bool
	// experimental marks an available provider whose behaviour may still
	// change; help and messages say so.
	experimental bool
	// workflowSince is the first SteerSpec/.github release (X.Y.Z) whose
	// strspc-check.yml accepts keyEnv as a secret, "" when every release
	// does; ci init warns for an older --workflow-ref.
	workflowSince string
	// endpointHosts describes, for messages, the hosts configEndpoint
	// accepts.
	endpointHosts string
	// configEndpoint reports whether the repository config may set u as the
	// endpoint on its own: u is parsed, and its host is set.
	configEndpoint func(u *url.URL) bool
}

// defaultEvalProvider is the provider init and ci init write.
const defaultEvalProvider = "claude"

// staticProviderName is the provider name that turns AI evaluation off, in
// the config (SPCFG-014) and on the command line. A YAML null does too.
const staticProviderName = "static-only"

// flagProviderName returns the provider a --provider value names: "null"
// on the command line is no evaluator, as a YAML null is in the config. The
// config string "null" is not: SPCFG-014 governs the config, not a flag.
func flagProviderName(v string) string {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "null") {
		return ""
	}
	return v
}

// evalProviders lists the providers the CLI knows, available or not.
// strspc-manager#67 tracks openrouter and ollama; openai is experimental.
var evalProviders = []evalProvider{
	{
		name: "claude", keyEnv: claude.EnvAPIKey, defaultModel: claude.DefaultModel, takesEffort: true, available: true,
		endpointHosts:  "anthropic.com",
		configEndpoint: func(u *url.URL) bool { return isHTTPS(u) && hostIsOrUnder(u, "anthropic.com") },
	},
	{
		name: "openai", keyEnv: openai.EnvAPIKey, defaultModel: openai.DefaultModel, takesEffort: true,
		available: true, experimental: true, workflowSince: "1.9.0",
		endpointHosts:  "api.openai.com",
		configEndpoint: func(u *url.URL) bool { return isHTTPS(u) && hostIs(u, "api.openai.com") },
	},
	{
		name: "openrouter", keyEnv: "OPENROUTER_API_KEY", takesEffort: true,
		endpointHosts:  "openrouter.ai",
		configEndpoint: func(u *url.URL) bool { return isHTTPS(u) && hostIs(u, "openrouter.ai") },
	},
	{
		// No API key, so no key to leak: any loopback endpoint, over http too.
		name:           "ollama",
		endpointHosts:  "a loopback host",
		configEndpoint: func(u *url.URL) bool { return checkHTTPS(u) == nil && isLoopbackHost(u.Hostname()) },
	},
}

// ciKeySecret is the API key secret the generated check workflow passes for
// provider: that provider's key. Several providers at once are #290.
func ciKeySecret(provider string) string { return lookupEvalProvider(provider).keyEnv }

// lookupEvalProvider returns the row for name, matched as strspc-manager
// matches provider names (trimmed, case-insensitive), or nil.
func lookupEvalProvider(name string) *evalProvider {
	name = strings.ToLower(strings.TrimSpace(name))
	for i := range evalProviders {
		if evalProviders[i].name == name {
			return &evalProviders[i]
		}
	}
	return nil
}

// errProviderNotOffered refuses a provider the CLI doesn't offer yet. It
// replaces providers.ErrProviderNotImplemented, which strspc-manager no
// longer returns since it implements every provider it recognises.
var errProviderNotOffered = errors.New("provider not implemented in strspc yet")

// buildEvalProvider is providers.New, except that a provider the CLI doesn't
// offer yet (a row of evalProviders not available) is refused as not
// implemented (errProviderNotOffered), even when strspc-manager can build it:
// the CLI enables a provider only once its key, defaults, doctor and ci init
// support are in place.
func buildEvalProvider(name string, opts providers.Options) (ruleeval.Provider, error) { //nolint:gocritic // providers.New signature
	if p := lookupEvalProvider(strings.TrimSpace(name)); p != nil && !p.available {
		return nil, fmt.Errorf("provider %q: %w", strings.TrimSpace(name), errProviderNotOffered)
	}
	return providers.New(name, opts)
}

// availableProviderNames lists the providers that can be configured today,
// static-only last: the values evaluator.provider takes, beside a YAML null.
func availableProviderNames() []string {
	var names []string
	for i := range evalProviders {
		if evalProviders[i].available {
			names = append(names, evalProviders[i].name)
		}
	}
	return append(names, staticProviderName)
}

// providerChoices is availableProviderNames for help text:
// "claude|openai|static-only".
func providerChoices() string { return strings.Join(availableProviderNames(), "|") }

// experimentalNote names the experimental providers for help text, such as
// " (openai is experimental)", or "" when there are none.
func experimentalNote() string {
	var names []string
	for i := range evalProviders {
		if evalProviders[i].available && evalProviders[i].experimental {
			names = append(names, evalProviders[i].name)
		}
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return " (" + names[0] + " is experimental)"
	}
	return " (" + strings.Join(names, ", ") + " are experimental)"
}

// aiProviderNames is availableProviderNames without static-only.
func aiProviderNames() []string {
	names := availableProviderNames()
	return names[:len(names)-1]
}

// aiProviderChoices names the available AI providers for messages:
// "claude", or "claude or openai".
func aiProviderChoices() string {
	names := aiProviderNames()
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// endpointFlagHelp is the help text of --endpoint, shared by check and rule
// verify.
const endpointFlagHelp = "provider endpoint URL; opts in to a host the repository config may not set (also $" + envEvaluatorEndpoint + ")"

// effortChoices is the help text of --effort, shared by check and rule verify.
const effortChoices = "reasoning effort (overrides evaluator.effort): low|medium|high|xhigh|max"

// checkEffort refuses an effort for a provider that has no such setting,
// rather than ignoring it. An unknown provider is left to strspc-manager,
// which reports it.
func checkEffort(provider, effort string) error {
	p := lookupEvalProvider(provider)
	if p == nil || p.takesEffort || strings.TrimSpace(effort) == "" {
		return nil
	}
	return fmt.Errorf("evaluator.effort %q is set, but provider %q has no reasoning-effort setting: remove it or --effort", effort, p.name)
}

func isHTTPS(u *url.URL) bool { return strings.EqualFold(u.Scheme, "https") }

func hostIs(u *url.URL, host string) bool { return strings.EqualFold(u.Hostname(), host) }

// hostIsOrUnder reports whether u's host is domain or a subdomain of it.
func hostIsOrUnder(u *url.URL, domain string) bool {
	h := strings.ToLower(u.Hostname())
	return h == domain || strings.HasSuffix(h, "."+domain)
}
