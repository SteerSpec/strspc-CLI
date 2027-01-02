package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/evalcache"
	"github.com/SteerSpec/strspc-manager/src/inherit"
	"github.com/SteerSpec/strspc-manager/src/realmresolve"
	"github.com/SteerSpec/strspc-manager/src/remote"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
)

// newEvalProvider builds the AI provider named in the configuration.
// Package-level so tests can substitute a stub (same pattern as
// newSchemaFetcher in lint.go).
var newEvalProvider = buildEvalProvider

// Output formats accepted by --format.
const (
	formatHuman  = "human"
	formatJSON   = "json"
	formatGitHub = "github"
)

// checkOutput is the JSON representation of a check run; it also feeds the
// GitHub step summary.
type checkOutput struct {
	OK         bool   `json:"ok"`
	ExitCode   int    `json:"exit_code"`
	StaticOnly bool   `json:"static_only"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	RuleCount  int    `json:"rule_count"`
	// StandardSkipped counts the rules of RuleCount that are a Standard
	// Realm's, which are never evaluated (STDRLM-011, RE005 or RE006).
	StandardSkipped int    `json:"standard_skipped"`
	SourceCount     int    `json:"source_count"`
	Diff            string `json:"diff,omitempty"`
	// CoreVersion is the core release --core-version made the run use, in
	// place of CorePinned, the ref the config pins.
	CoreVersion string                `json:"core_version,omitempty"`
	CorePinned  string                `json:"core_pinned,omitempty"`
	Usage       *ruleeval.Usage       `json:"usage,omitempty"`
	Diagnostics []explainedDiagnostic `json:"diagnostics"`
	// Error carries the fatal cause (configuration, resolution, provider) so
	// JSON consumers do not have to parse stderr.
	Error string `json:"error,omitempty"`
}

// checkOptions collects the flags of `strspc check`.
type checkOptions struct {
	diff       diffFlags
	format     string
	provider   string
	model      string
	effort     string // overrides evaluator.effort
	endpoint   string
	staticOnly bool
	// coreVersion is --core-version: the core release to use for the run.
	coreVersion string
	noCache     bool
	verbose     bool
	explain     bool
	jsonAlias   bool // hidden --json, kept for scripts written against 1.x
}

func newCheckCmd() *cobra.Command {
	var o checkOptions

	cmd := &cobra.Command{
		Use:   "check [path]",
		Short: "Evaluate code changes against resolved rules",
		Long: "Evaluate a code diff against the rules declared in .strspc/config.yaml.\n\n" +
			"Rules are resolved from the configured sources (local directories or github:// references,\n" +
			"cached under .strspc/cache/), then the diff is sent to the configured AI provider which\n" +
			"returns one verdict per rule. Violations of rules whose state is listed in fail_on fail\n" +
			"the check; other violations are warnings.\n\n" +
			"Diff selection, highest precedence first: --diff-file, --staged, --pr, --base,\n" +
			"$GITHUB_BASE_REF (origin/<ref>, fetched when missing), then the working tree vs HEAD.\n" +
			"--pr and --base diff from the merge base with HEAD. The rule files under rules/ and\n" +
			".strspc/config.yaml are evaluated like any other file (SPCFGSRC-004), and a rule the diff edits\n" +
			"goes with it as context, not judged itself; with --diff-file, whose head side isn't known, it\n" +
			"goes without. Never evaluated: the tool state strspc writes under .strspc/, the records of\n" +
			"earlier verdicts (verified/) and the evaluation cache (cache/, cache.db and its .recover.lock and\n" +
			".recover.tmp), and .beads/issues.jsonl, the beads tracker's export. Every other file under\n" +
			".strspc/, such as its .gitignore, is evaluated.\n\n" +
			coreVersionHelp +
			"Exit codes: 0 compliant, 1 violations in fail_on states, 2 configuration or rule\n" +
			"resolution error, 3 AI provider unavailable (no API key, rejected credentials),\n" +
			"4 the JSON report could not be written.\n" +
			"--static-only (or evaluator.provider: null) skips AI evaluation and exits 0 after\n" +
			"resolving the rule sources.",
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd := "."
			if len(args) > 0 {
				cwd = args[0]
			}
			if o.jsonAlias && o.format == formatHuman {
				o.format = formatJSON
			}
			return runCheck(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), cwd, &o)
		},
	}

	f := cmd.Flags()
	f.StringVar(&o.diff.Base, "base", "", "git ref to diff against (merge base with HEAD → working tree)")
	f.BoolVar(&o.diff.Staged, "staged", false, "evaluate staged changes only (index vs HEAD)")
	f.IntVar(&o.diff.PR, "pr", 0, "GitHub PR number: diff against its base (requires gh CLI)")
	f.StringVar(&o.diff.DiffFile, "diff-file", "", "read a unified diff from this file instead of git")
	f.StringVar(&o.format, "format", formatHuman, "output format: human|json|github")
	f.StringVar(&o.provider, "provider", "", "AI provider (overrides evaluator.provider): "+providerChoices()+experimentalNote())
	f.StringVar(&o.model, "model", "", "model identifier (overrides evaluator.model)")
	f.StringVar(&o.effort, "effort", "", effortChoices)
	f.StringVar(&o.endpoint, "endpoint", "", endpointFlagHelp)
	f.BoolVar(&o.staticOnly, "static-only", false, "skip AI evaluation; resolve sources and run structural checks only")
	f.StringVar(&o.coreVersion, "core-version", "", coreVersionFlagHelp)
	f.BoolVar(&o.noCache, "no-cache", false, "do not read or write the evaluation cache (.strspc/cache.db)")
	f.BoolVar(&o.verbose, "verbose", false, "print resolution, cache and usage details to stderr")
	f.BoolVar(&o.explain, "explain", false, "explain what each diagnostic code means and how to fix it (human and json formats)")
	f.BoolVar(&o.jsonAlias, "json", false, "alias for --format json")
	_ = f.MarkHidden("json")

	return cmd
}

// realmTree is a source's manifest, the directory holding it, and what it
// resolved to.
type realmTree struct {
	dir      string
	manifest *entity.RealmFile
	resolved *realmresolve.ResolveResult
}

// checkRun carries the state of one invocation across its phases.
type checkRun struct {
	ctx    context.Context
	out    io.Writer
	errOut io.Writer
	cwd    string
	opts   checkOptions

	cfg     *strspcConfig
	entries []ruleresolve.SourceEntry
	// coreTag is the core release --core-version set for the run, and
	// corePinned the ref the config pins; both "" without the flag.
	coreTag, corePinned string
	ttl                 time.Duration
	failOn              []string
	evaluateOn          []string

	static       bool
	providerName string
	provider     ruleeval.Provider
	model        string
	effort       string

	fetcher  *remote.Fetcher
	resolved []*ruleresolve.ResolvedFile
	notices  []result.Diagnostic // non-fatal resolution and cache diagnostics
	inputs   []ruleeval.RuleInput

	resolutionDiags []result.Diagnostic // every resolution diagnostic, when resolution failed

	chains       map[string]*realmresolve.Inheritance     // resolved chains by inheriting EUID, unique across sources (RSV005)
	sourceRealms map[string]string                        // realm ID by source, for sources with a manifest
	realmTrees   map[string]*realmTree                    // resolved manifest by source, for sources with a manifest
	extended     map[string]map[string][]inherit.Extended // extends targets by source, then by qualified rule ID

	repoDir    string
	diffSource diffSource
	diff       string

	// offline resolves the local sources only, for strspc sources --local:
	// github:// sources and dependencies are never fetched, and the
	// resolution errors that only say a remote realm wasn't fetched are
	// left out (offlineResolutionError).
	offline bool
}

func runCheck(ctx context.Context, out, errOut io.Writer, cwd string, o *checkOptions) error {
	r := &checkRun{ctx: ctx, out: out, errOut: errOut, cwd: cwd, opts: *o}

	switch o.format {
	case formatHuman, formatJSON, formatGitHub:
	default:
		return r.fail(exitConfig, fmt.Errorf("invalid --format %q: must be human, json or github", o.format))
	}
	if o.explain && o.format == formatGitHub {
		return r.fail(exitConfig, errors.New("--explain cannot be used with --format github: annotations cannot carry explanations"))
	}

	if err := r.loadConfig(); err != nil {
		return r.fail(exitConfig, err, configSchemaDiagnostics(err)...)
	}
	if code, err := r.buildProvider(); err != nil {
		return r.fail(code, err)
	}
	if err := r.resolveRules(); err != nil {
		return r.fail(exitConfig, err)
	}
	if err := r.validateRuleSchemas(); err != nil {
		return r.fail(exitConfig, err)
	}
	if !r.static {
		if err := r.collectDiff(); err != nil {
			return r.fail(exitConfig, err)
		}
	}
	return r.evaluate()
}

// fail reports a fatal error in the selected format and wraps it with the
// exit code. The diagnostics gathered so far are shown so that, for
// example, a resolution failure lists the offending source.
func (r *checkRun) fail(code int, err error, diags ...result.Diagnostic) error {
	var already *exitError
	if errors.As(err, &already) {
		return err // reported by the phase that produced it
	}
	switch r.opts.format {
	case formatJSON:
		out := r.output(code, diags)
		out.Error = err.Error()
		_ = r.writeJSONOutput(&out)
	case formatGitHub:
		writeGitHubAnnotations(r.out, diags)
		writeln(r.out, githubErrorAnnotation(err))
		out := r.output(code, diags)
		out.Error = err.Error()
		_ = appendGitHubStepSummary(os.Getenv("GITHUB_STEP_SUMMARY"), &out)
	default:
		if len(diags) > 0 {
			outputDiagnostics(r.out, &result.Result{Diagnostics: withLineInPath(diags)}, r.opts.explain)
		}
	}
	return withExitCode(code, err)
}

// loadConfig reads .strspc/config.yaml, validates it against the config.v1
// schema before anything in it is used (a *configSchemaError when it doesn't
// match), and normalises the settings used by the check. Structural problems
// the check cannot work around (no rule source, unknown lifecycle state
// codes, a fail_on state that evaluate_on leaves out) are configuration
// errors too.
func (r *checkRun) loadConfig() error {
	cfg, err := loadStrspcConfig(r.ctx, r.cwd)
	if err != nil {
		return err
	}
	return r.useConfig(cfg)
}

// useConfig takes cfg, a parsed configuration, as the run's: the part of
// loadConfig after the file is read and validated.
func (r *checkRun) useConfig(cfg *strspcConfig) error {
	var err error
	r.cfg = cfg

	r.entries, err = buildSourceEntries(cfg)
	if err != nil {
		return fmt.Errorf("rules in .strspc/config.yaml: %w", err)
	}
	if err := checkLocalSources(r.cwd, r.entries); err != nil {
		return err
	}
	if r.opts.coreVersion != "" {
		if r.coreTag, r.corePinned, err = applyCoreVersion(r.ctx, r.entries, r.opts.coreVersion); err != nil {
			return err
		}
		r.logCoreVersion()
	}
	if len(r.entries) == 0 {
		// `strspc init` has written a core source since 1.15, so an empty
		// list is a broken configuration, not a fresh project.
		return errors.New("no rule sources configured in .strspc/config.yaml: rules: must list at least one source (core rule SPCFG-004)")
	}

	if cfg.Cache.TTL != "" {
		r.ttl, err = time.ParseDuration(cfg.Cache.TTL)
		if err != nil {
			return fmt.Errorf("parsing cache.ttl %q: %w", cfg.Cache.TTL, err)
		}
	}

	r.failOn = normalizeStateCodes(cfg.FailOn)
	if err := validateStateCodes("fail_on", r.failOn); err != nil {
		return err
	}
	if cfg.EvaluateOn != nil {
		// An explicit `evaluate_on: []` means "evaluate nothing"; only an
		// absent key falls back to the ruleeval default.
		r.evaluateOn = normalizeStateCodes(cfg.EvaluateOn)
		if err := validateStateCodes("evaluate_on", r.evaluateOn); err != nil {
			return err
		}
	}
	// The two lists alone decide SPCFG-013, and they and the configured
	// provider SPCFGFAIL-004, so both are checked here, before the provider
	// is built: a static-only run meets them too, and a missing API key
	// doesn't hide them.
	if err := checkFailOnEvaluated(r.failOn, r.evaluateOn); err != nil {
		return err
	}
	return checkFailOnHasEvaluator(r.failOn, cfg.Evaluator.Provider)
}

// buildProvider decides between static-only and AI evaluation and constructs
// the provider. It runs before resolution so that a missing API key is
// reported as "provider unavailable" (exit 3) even when the sources cannot
// be reached.
func (r *checkRun) buildProvider() (int, error) {
	r.providerName = r.cfg.Evaluator.Provider
	if r.opts.provider != "" {
		r.providerName = flagProviderName(r.opts.provider)
	}
	r.model = r.cfg.Evaluator.Model
	if r.opts.model != "" {
		r.model = r.opts.model
	}
	r.effort = r.cfg.Evaluator.Effort
	if r.opts.effort != "" {
		r.effort = strings.TrimSpace(r.opts.effort)
	}

	// Triage with a static-only provider is an error, not a static run: the
	// configuration would run without it unnoticed. --static-only asks for
	// no AI at all, so it skips both.
	if !r.opts.staticOnly {
		if err := checkTriage(r.cfg.Evaluator.Triage, r.providerName); err != nil {
			return exitConfig, err
		}
	}
	if r.opts.staticOnly || !providers.HasEvaluator(r.providerName) {
		// No provider will be built, so a custom endpoint left in the config
		// is irrelevant and must not fail the static modes.
		r.static = true
		return exitOK, nil
	}
	// HasEvaluator and the factory take the name as written: only a null
	// is no provider, so one of spaces is unknown (SPCFG-014). Lookups and
	// messages take it trimmed, as the factory matches it.
	rawProvider := r.providerName
	r.providerName = strings.TrimSpace(rawProvider)
	if err := rejectControlChars("evaluator.provider", r.providerName); err != nil {
		return exitConfig, err
	}
	if err := rejectControlChars("evaluator.model", r.model); err != nil {
		return exitConfig, err
	}
	if err := rejectControlChars("evaluator.effort", r.effort); err != nil {
		return exitConfig, err
	}
	if err := checkEffort(r.providerName, r.effort); err != nil {
		return exitConfig, err
	}

	endpoint, err := resolveEndpoint(r.providerName, r.cfg.Evaluator.Endpoint, r.opts.endpoint, os.Getenv(envEvaluatorEndpoint))
	if err != nil {
		return exitConfig, err
	}

	// The model a run reports is the provider's, which with triage names
	// both models (jev-1.14.0+claude-…), as the cache keys do.
	p, err := newEvalProvider(rawProvider, providers.Options{
		Model:    r.model,
		Endpoint: endpoint,
		Effort:   r.effort,
		Triage:   r.cfg.Evaluator.Triage.options(),
	})
	switch {
	case err == nil:
		r.provider = p
		if d, ok := p.(ruleeval.Describer); ok && d.Model() != "" {
			r.model = d.Model()
		}
		if err := rejectControlChars("evaluator.model", r.model); err != nil {
			return exitConfig, err
		}
		return exitOK, nil
	case errors.Is(err, providers.ErrStatic):
		r.static = true
		return exitOK, nil
	case errors.Is(err, ruleeval.ErrUnavailable):
		return exitUnavailable, fmt.Errorf("provider %q unavailable: %w (run with --static-only to skip AI evaluation)", r.providerName, err)
	case errors.Is(err, errProviderNotOffered), errors.Is(err, providers.ErrUnknownProvider):
		return exitConfig, providerNameError(r.providerName, err)
	default:
		return exitConfig, fmt.Errorf("configuring evaluator %q: %w", r.providerName, err)
	}
}

// providerNameError says why providers.New refused the provider name: not
// implemented yet, or unknown, which carries SPCFG-014's advice for static
// and "null".
func providerNameError(name string, err error) error {
	if errors.Is(err, errProviderNotOffered) {
		return fmt.Errorf("evaluator.provider %q is not implemented yet; use %s, or static-only (or a bare null) for static checks: %w", name, aiProviderChoices(), err)
	}
	return fmt.Errorf("evaluator.provider %q is not a known provider (%s): %w", name, providerChoices(), err)
}

// checkProviderName refuses a provider name the factory refuses as such
// (unknown or not implemented, exit 2), without building it: it is asked
// with no key, so a missing or refused key (ruleeval.ErrUnavailable), which
// says nothing of the name, passes. For runs that build no provider, such
// as rule verify --dry-run.
func checkProviderName(name string) error {
	_, err := buildEvalProvider(name, providers.Options{})
	if errors.Is(err, errProviderNotOffered) || errors.Is(err, providers.ErrUnknownProvider) {
		return providerNameError(strings.TrimSpace(name), err)
	}
	return nil
}

// resolveRules fetches every configured source (github:// ones into
// .strspc/cache/) and validates the realm dependencies of sources that ship
// a realm.json. Any error-severity diagnostic aborts the check.
func (r *checkRun) resolveRules() error {
	if err := r.resolveSources(); err != nil {
		return r.fail(exitConfig, err, r.resolutionDiags...)
	}
	return nil
}

// resolveSources is resolveRules without the reporting: on failure the
// diagnostics are left in r.resolutionDiags for the caller to render.
func (r *checkRun) resolveSources() error {
	cacheDir := filepath.Join(r.cwd, ".strspc", "cache")
	entries := r.entries
	opts := []ruleresolve.Option{ruleresolve.WithBaseDir(r.cwd)}
	if r.offline {
		// No cache and no fetcher: a github:// source is never read, so it
		// is left out here and listed by its URL instead. Only one check
		// would fetch is left out: any other is refused here, whoever runs
		// the offline resolution.
		for _, e := range entries {
			if isLocalSource(e.Source) {
				continue
			}
			if err := checkRemoteSource(e.Source); err != nil {
				return withExitCode(exitConfig, fmt.Errorf("source %s: %w", printableText(e.Source), err))
			}
		}
		entries = slices.DeleteFunc(slices.Clone(entries), func(e ruleresolve.SourceEntry) bool { return !isLocalSource(e.Source) })
	} else {
		// The fetcher writes below .strspc/cache: no link on the way, or in it.
		if err := checkProjectCache(r.cwd); err != nil {
			return withExitCode(exitConfig, err)
		}
		r.fetcher = newRemoteFetcher(cacheDir, r.ttl)
		// A pinned ref's tarball comes from the user cache once any project
		// fetched it, so a new project resolves it offline too.
		r.fetcher.Client = newTarballCacheClient()
		opts = append(opts, ruleresolve.WithCacheDir(cacheDir), ruleresolve.WithRemoteFetcher(r.fetcher))
		if r.ttl > 0 {
			opts = append(opts, ruleresolve.WithCacheTTL(r.ttl))
		}
	}
	resolver, err := ruleresolve.New(entries, opts...)
	if err != nil {
		return fmt.Errorf("initializing resolver: %w", err)
	}

	resolved, res := resolver.Resolve(r.ctx)
	diags := append([]result.Diagnostic(nil), res.Diagnostics...)
	if res.OK() {
		if err := r.checkDependencySources(); err != nil {
			return err
		}
		// Only once every source is in place: a failed download must not be
		// retried here (and time out twice).
		diags = append(diags, r.resolveRealmDeps(cacheDir)...)
	}

	if r.offline {
		diags = offlineDiagnostics(diags)
	}
	var fatal int
	for _, d := range diags {
		if d.Severity == result.Error {
			fatal++
		} else {
			r.notices = append(r.notices, d)
		}
	}
	if fatal > 0 {
		r.resolutionDiags = diags
		return fmt.Errorf("rule resolution failed with %d error(s)", fatal)
	}
	r.resolved = resolved
	r.verbosef("sources: %d resolved, %d entity file(s)", len(r.entries), len(resolved))
	return nil
}

// validateRuleSchemas checks what the evaluation reads against its schemas
// before any of it is used (SEC-006). Every command that resolves the
// configured sources calls it right after: check, rule verify, refs, rule
// show and standards coverage. It
// validates every resolved entity file and the manifest governing it, the
// manifests of each source realm and its sub-realms, and the tree of each
// realm they depend on, directly or through an inherited or extended rule.
// What the resolvers returned must then equal what was validated, and
// resolving again must give the same.
func (r *checkRun) validateRuleSchemas() error {
	v := newSchemaValidator(r.ctx)
	v.coreTag = r.coreTag
	for _, rf := range r.resolved {
		data, err := os.ReadFile(rf.Path)
		if err != nil {
			return fmt.Errorf("reading %s: %w", rf.Path, err)
		}
		if err := v.validateEntityFile(rf.Path, data); err != nil {
			return fmt.Errorf("validating a rule file: %w", err)
		}
	}
	deps := map[string][]depRealm{} // by source
	for _, s := range slices.Sorted(maps.Keys(r.realmTrees)) {
		t := r.realmTrees[s]
		if err := v.validateManifestIn(t.dir); err != nil {
			return fmt.Errorf("validating a source realm: %w", err)
		}
		if err := v.checkSourceManifest(t.dir, t.manifest); err != nil {
			return fmt.Errorf("checking a source realm: %w", err)
		}
		var subs []*realmresolve.ResolvedRealm
		if t.resolved != nil {
			subs = t.resolved.SubRealms
		}
		if err := v.indexRealm(s, t.dir, t.manifest, subs...); err != nil {
			return fmt.Errorf("indexing a source realm: %w", err)
		}
		if t.resolved == nil {
			continue
		}
		for _, sub := range t.resolved.SubRealms {
			if err := v.validateManifestIn(sub.Dir); err != nil {
				return fmt.Errorf("validating a sub-realm: %w", err)
			}
			if err := v.checkManifest(sub.Dir, sub.Realm, t.manifest); err != nil {
				return fmt.Errorf("checking a sub-realm: %w", err)
			}
		}
		deps[s] = sourceDependencies(s, t)
	}
	for _, s := range slices.Sorted(maps.Keys(deps)) {
		if err := r.validateDependencies(v, s, deps[s]); err != nil {
			return fmt.Errorf("validating the dependencies of %s: %w", s, err)
		}
	}
	// Last: the validations above all add to the manifests that chose a schema.
	if err := v.validateGoverning(); err != nil {
		return fmt.Errorf("validating the manifests that chose schemas: %w", err)
	}
	if err := r.checkConsumed(v); err != nil {
		return fmt.Errorf("checking what will be evaluated: %w", err)
	}
	if err := r.checkExtendsCopies(v); err != nil {
		return fmt.Errorf("checking the copies of extended rules: %w", err)
	}
	// After those two, whose errors say which entity or rule it is.
	if err := r.checkResolutionCurrent(); err != nil {
		return fmt.Errorf("checking that the resolution is current: %w", err)
	}
	r.verbosef("schemas: %d file(s) validated", len(v.done))
	return nil
}

// realmResolver returns a resolver that fetches through the run's cache, for
// the realm in dir fetched from origin, or a local one when origin is nil.
// A local realm gets the per-realm source root (managerSourceRoot), with the
// run's directory as the project directory. The extra options come last, so
// they win.
func (r *checkRun) realmResolver(cacheDir, dir string, origin *remote.Ref, extra ...realmresolve.Option) *realmresolve.RealmResolver {
	var opts []realmresolve.Option
	if origin == nil {
		opts = managerSourceRoot(dir, r.cwd)
	}
	if r.offline {
		// No cache directory and no fetcher: a github:// dependency fails
		// to resolve (RR012) without a request.
		return realmresolve.New(opts...)
	}
	opts = append(opts,
		realmresolve.WithCacheDir(cacheDir),
		realmresolve.WithRemoteFetcher(r.fetcher),
		realmresolve.WithCacheTTL(r.ttl),
	)
	if origin != nil {
		// The cache holds only the fetched subtree; the origin lets
		// realmresolve rebase relative dependencies (`../core/`, also those of
		// sub-realms) onto the repository at the same ref.
		opts = append(opts, realmresolve.WithOrigin(*origin))
	}
	return realmresolve.New(append(opts, extra...)...)
}

// resolveRealmDeps validates realm.json dependencies of every source that
// has a manifest. Dependencies are read-only references for the realm's
// own authoring (SPEC §2.8); their rules are not evaluated here, only
// resolved so that a broken or colliding dependency surfaces in the check.
// The exceptions, kept for buildInputs, are an entity's inheritance chain, as
// the rules it inherits are that entity's rules (ENT-009), and the rules an
// `extends` note names, which are read with the rule that extends them. Every
// realm is resolved: one with nothing to fetch can still hold a broken
// reference.
func (r *checkRun) resolveRealmDeps(cacheDir string) []result.Diagnostic {
	var diags []result.Diagnostic
	r.chains = make(map[string]*realmresolve.Inheritance)
	r.sourceRealms = make(map[string]string)
	r.realmTrees = make(map[string]*realmTree)
	r.extended = make(map[string]map[string][]inherit.Extended)
	for _, e := range r.entries {
		dir, err := r.sourceDir(e)
		if err != nil || dir == "" {
			continue // unreachable remote sources were already reported by the resolver
		}
		manifest := filepath.Join(dir, "realm.json")
		if _, err := os.Stat(manifest); err != nil {
			continue
		}
		rf, err := entity.LoadRealm(manifest)
		if err != nil {
			diags = append(diags, result.Diagnostic{
				Module:   "realm-resolve",
				Code:     "RR008",
				Severity: result.Error,
				Message:  fmt.Sprintf("cannot load realm.json: %v", err),
				Path:     manifest,
			})
			continue
		}
		r.sourceRealms[e.Source] = rf.Realm.ID
		rf = withCoreDependency(rf, r.coreTag) // --core-version
		var origin *remote.Ref
		if strings.HasPrefix(e.Source, remote.Scheme) {
			if ref, err := remote.ParseGitHub(e.Source); err == nil {
				origin = &ref
			}
		}
		rr := r.realmResolver(cacheDir, dir, origin)
		out, res := rr.Resolve(r.ctx, rf, dir)
		diags = append(diags, res.Diagnostics...)
		r.realmTrees[e.Source] = &realmTree{dir: dir, manifest: rf, resolved: out}
		for _, c := range out.Inheritance {
			r.chains[c.Entity.Entity.Entity.ID] = c
		}
		r.extended[e.Source] = out.Extended
		r.verbosef("realm %s: %d dependency(ies) resolved, %d inheritance chain(s)", rf.Realm.ID, len(out.Dependencies), len(out.Inheritance))
	}
	return diags
}

// checkDependencySources refuses, before resolveRealmDeps opens them, the
// local dependency sources that checkDependencySources refuses in the
// manifest of each source realm. Outside a git repository, those of a local
// source must resolve inside the project directory.
func (r *checkRun) checkDependencySources() error {
	seen := &dirSet{}
	for _, e := range r.entries {
		dir, err := r.sourceDir(e)
		if err != nil || dir == "" {
			continue // as resolveRealmDeps does
		}
		rf, err := loadRealmIfAny(dir)
		switch {
		case err != nil || rf == nil:
		case isLocalSource(e.Source):
			var root string
			if root, err = sourceRoot(dir, r.cwd); err == nil {
				err = walkDependencySourcesIn(root, dir, rf, seen, nil)
			}
		default:
			err = checkCachedDependencySources(dir, rf, seen)
		}
		if err != nil {
			return fmt.Errorf("source %s: %w", printableText(e.Source), err)
		}
	}
	return nil
}

// sourceDir returns the local directory holding a source: the path itself
// for local sources, the cache directory for github:// ones (already
// downloaded by the resolver, so this never hits the network).
func (r *checkRun) sourceDir(e ruleresolve.SourceEntry) (string, error) {
	if r.offline && !isLocalSource(e.Source) {
		return "", nil
	}
	if strings.HasPrefix(e.Source, remote.Scheme) {
		ref, err := remote.ParseGitHub(e.Source)
		if err != nil {
			return "", err
		}
		return r.fetcher.EnsureDir(r.ctx, ref)
	}
	if strings.Contains(e.Source, "://") {
		return "", nil
	}
	p := e.Source
	if !filepath.IsAbs(p) {
		p = filepath.Join(r.cwd, p)
	}
	return filepath.Abs(p)
}

// collectDiff locates the git repository and produces the diff to evaluate.
func (r *checkRun) collectDiff() error {
	r.diffSource = resolveDiffSource(r.opts.diff, os.Getenv)

	repoDir, err := gitRoot(r.cwd)
	if err != nil {
		if r.diffSource.Kind == diffFromFile {
			repoDir = "" // a diff file needs no repository
		} else {
			return err
		}
	}
	r.repoDir = repoDir

	subDir := "."
	if repoDir != "" {
		subDir, err = repoRelative(repoDir, r.cwd)
		if err != nil {
			return err
		}
	}

	r.diff, err = collectDiff(r.ctx, repoDir, subDir, r.diffSource)
	if err != nil {
		return err
	}
	r.notices = append(r.notices, binaryFileNotices(r.diff)...)
	r.verbosef("diff: %s (%d bytes, %d file(s))", r.diffSource, len(r.diff), strings.Count(r.diff, "\ndiff --git ")+boolInt(strings.HasPrefix(r.diff, "diff --git ")))
	return nil
}

// buildInputs flattens the resolved files into rule inputs, tagging each
// with its source and scope so the provider can restrict local rules to
// their own directory and the cache key reflects both. An entity with an
// inheritance chain contributes its effective rule set, a rule of a configured
// source that inheriting entities replace is annotated as such, and a rule
// with an `extends` note carries the rules it names.
//
// An inherited rule whose owner entity is itself in a configured source is
// evaluated once, under its owner, when that copy is judged against every file
// the inheriting entity's copy would be: so each verdict and violation is
// reported once. An override the inheriting entity declares is its own rule,
// and stays (RUL-020).
func (r *checkRun) buildInputs() {
	labelBase := r.repoDir
	if labelBase == "" {
		labelBase = r.cwd
	}
	effective := make(map[string][]inherit.Rule, len(r.chains))
	sets := make([][]inherit.Rule, 0, len(r.chains))
	for id, c := range r.chains {
		effective[id] = inherit.Effective(c.Entity, c.Ancestors, r.evaluateOn)
		sets = append(sets, effective[id])
	}
	overriddenBy := inherit.OverriddenBy(sets...)

	// The configured sources holding each entity, by <realm-id>:<EUID>. An
	// entity of a sub-realm is under the source realm's ID, as the Realm
	// resolution names the owner of a rule inherited from it.
	owners := make(map[string][]evaluatedSource)
	for _, rf := range r.resolved {
		realmID, ok := r.sourceRealms[rf.Origin.Source]
		if !ok {
			continue
		}
		src := evaluatedSource{label: r.sourceLabel(rf, labelBase), scope: rf.Origin.Scope}
		var walk func(*entity.File)
		walk = func(f *entity.File) {
			key := realmID + ":" + f.Entity.ID
			owners[key] = append(owners[key], src)
			for i := range f.SubEntities {
				walk(&f.SubEntities[i])
			}
		}
		walk(rf.File)
	}

	for _, rf := range r.resolved {
		label := r.sourceLabel(rf, labelBase)
		here := evaluatedSource{label: label, scope: rf.Origin.Scope}
		evaluatedElsewhere := func(ir *inherit.Rule) bool {
			if ir.InheritedBy == "" {
				return false
			}
			for _, o := range owners[ir.OwnerRealm+":"+ir.Owner] {
				if o.covers(here) {
					return true
				}
			}
			return false
		}
		ins := r.entityInputs(rf.File, rf.Path, effective, evaluatedElsewhere)
		ruleeval.AnnotateRealmKind(ins, rf.RealmKind)
		for i := range ins {
			ins[i].Source = label
			ins[i].Scope = string(rf.Origin.Scope)
		}
		if realmID, ok := r.sourceRealms[rf.Origin.Source]; ok {
			ruleeval.AnnotateOverriddenBy(ins, realmID, overriddenBy)
			ruleeval.AnnotateExtended(ins, realmID, r.extended[rf.Origin.Source])
		}
		r.inputs = append(r.inputs, ins...)
	}
}

// evaluatedSource is a configured source as it bounds what its rules are
// judged against: a local source's rules only see files under its directory.
type evaluatedSource struct {
	label string
	scope ruleresolve.Scope
}

// covers reports whether rules of s are judged against every file that rules
// of t are: s is global, is the same source, or is a local directory holding
// t, itself local. Labels of local directories end in "/".
func (s evaluatedSource) covers(t evaluatedSource) bool {
	switch {
	case s.scope != ruleresolve.ScopeLocal || s == t:
		return true
	case t.scope != ruleresolve.ScopeLocal || strings.Contains(s.label, "://") || strings.Contains(t.label, "://"):
		return false
	}
	return (s.label == "./" && !strings.HasPrefix(t.label, "../")) || strings.HasPrefix(t.label, s.label)
}

// entityInputs returns the rule inputs of f and its sub-entities. An entity
// that declares `inherits` without a resolved chain is outside any realm
// that could resolve it: its own rules are kept and CHK003 reports the rest
// as not evaluated. An inherited rule for which skip is true is left out, as
// it is evaluated under its owner.
func (r *checkRun) entityInputs(f *entity.File, path string, effective map[string][]inherit.Rule, skip func(*inherit.Rule) bool) []ruleeval.RuleInput {
	var ins []ruleeval.RuleInput
	if rules, ok := effective[f.Entity.ID]; ok {
		kept := make([]inherit.Rule, 0, len(rules))
		for i := range rules {
			if !skip(&rules[i]) {
				kept = append(kept, rules[i])
			}
		}
		ins = ruleeval.RuleInputsFromEffective(f.Entity.ID, kept)
	} else {
		own := *f
		own.SubEntities = nil
		ins = ruleeval.RuleInputsFromFile(&own)
		if f.Entity.Inherits != "" {
			r.notices = append(r.notices, result.Diagnostic{
				Module:   "strspc",
				Code:     "CHK003",
				Severity: result.Warning,
				Path:     path,
				Message:  fmt.Sprintf("entity %s inherits %q but its source has no realm.json to resolve it from; the inherited rules are not evaluated", f.Entity.ID, f.Entity.Inherits),
			})
		}
	}
	for i := range f.SubEntities {
		ins = append(ins, r.entityInputs(&f.SubEntities[i], path, effective, skip)...)
	}
	return ins
}

// sourceLabel names a source the way paths appear in the diff: repository
// relative for local directories, the normalised URI for remote ones.
func (r *checkRun) sourceLabel(rf *ruleresolve.ResolvedFile, base string) string {
	if strings.Contains(rf.ResolvedSource, "://") {
		return rf.ResolvedSource
	}
	rel, err := repoRelative(base, rf.ResolvedSource)
	if err != nil {
		return rf.Origin.Source
	}
	if rel == "." {
		return "./"
	}
	return rel + "/"
}

// ruleFiles returns the entity files of the loaded local rule sources, for
// ruleeval.WithRuleFiles: a rule the diff edits goes with it as context and
// is not judged itself. Each path is the one the diff names, relative to the
// repository root (the run's directory outside one) with forward slashes,
// and each content is the diff's head side: the index for --staged, else the
// working tree, which every diff collected from git ends at. A diff file
// gets none (evaluate). A file that can't be read is left out: its edits are
// judged as any other file's.
func (r *checkRun) ruleFiles() []ruleeval.RuleFile {
	base := r.repoDir
	if base == "" {
		base = r.cwd
	}
	seen := map[string]bool{}
	var out []ruleeval.RuleFile
	for _, rf := range r.resolved {
		if !isLocalSource(rf.Origin.Source) {
			continue
		}
		rel, err := repoRelativeFile(base, rf.Path)
		if err != nil {
			continue
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		content, err := r.headContent(rf.Path, rel)
		if err != nil {
			r.verbosef("rule files: %s left out of the context: %v", printableText(rel), err)
			continue
		}
		out = append(out, ruleeval.RuleFile{Path: rel, Content: content})
	}
	return out
}

// headContent returns the content of the file at path, rel in the
// repository, on the diff's head side.
func (r *checkRun) headContent(path, rel string) (string, error) {
	if r.diffSource.Kind == diffFromStaged && r.repoDir != "" {
		out, err := git(r.ctx, r.repoDir, "show", ":"+rel)
		if err != nil {
			return "", fmt.Errorf("reading %s from the index: %w", rel, err)
		}
		return out, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", rel, err)
	}
	return string(data), nil
}

// evalCacheName is the evaluation cache below .strspc.
const evalCacheName = "cache.db"

// openEvalCache opens the evaluation cache, .strspc/cache.db, and prunes its
// expired entries. When the cache is locked or unusable it warns and returns
// nil: evaluation goes on without it. Call closeStore once done with a
// non-nil store.
func (r *checkRun) openEvalCache(ctx context.Context) (store *evalcache.Store, closeStore func()) {
	dbPath := filepath.Join(r.cwd, ".strspc", evalCacheName)
	// A cache.db reached through a link is never opened: the run goes on
	// without the cache, as for one that is unusable.
	if err := checkEvalCache(r.cwd); err != nil {
		writeWarning(r.errOut, "evaluation cache unavailable (%v); continuing without cache", err)
		return nil, nil
	}
	store, err := evalcache.Open(ctx, dbPath, evalcache.WithTTL(r.ttl))
	switch {
	case errors.Is(err, evalcache.ErrLocked):
		_, _ = fmt.Fprintf(r.errOut, "warning: evaluation cache is locked by another process; continuing without cache\n")
		return nil, nil
	case err != nil:
		writeWarning(r.errOut, "evaluation cache unavailable (%v); continuing without cache", err)
		return nil, nil
	}
	r.notices = append(r.notices, store.Diagnostics().Diagnostics...)
	// Get treats expired entries as misses but keeps them; prune so cache.db
	// does not grow with every distinct diff.
	if pruned, perr := store.Prune(); perr != nil {
		r.verbosef("cache: prune: %v", perr)
	} else if pruned > 0 {
		r.verbosef("cache: pruned %d expired entry(ies)", pruned)
	}
	r.verbosef("cache: %s (ttl %s)", dbPath, r.ttl)
	return store, func() {
		if cerr := store.Close(); cerr != nil {
			r.verbosef("cache: close: %v", cerr)
		}
	}
}

// evaluate runs the evaluator (static or AI) and reports the outcome.
func (r *checkRun) evaluate() error {
	r.buildInputs()

	evalOpts := []ruleeval.Option{
		ruleeval.WithStaticOnly(r.static),
		ruleeval.WithFailOn(r.failOn),
		ruleeval.WithConcurrency(3),
	}
	if r.evaluateOn != nil {
		evalOpts = append(evalOpts, ruleeval.WithEvaluateStates(r.evaluateOn))
	}
	// A diff file can come from any pair of commits, whose head side isn't
	// known here: its edited rules go without context rather than with a
	// version of the rule that may not be the one the diff leaves.
	if !r.static && strings.TrimSpace(r.diff) != "" && r.diffSource.Kind != diffFromFile {
		files := r.ruleFiles()
		evalOpts = append(evalOpts, ruleeval.WithRuleFiles(files))
		if edited := ruleeval.EditedRules(r.diff, files); len(edited) > 0 {
			r.verbosef("rule files: %d rule(s) the diff edits go with it as context", len(edited))
		}
	}

	obs := &checkObserver{}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	obs.cancel = cancel
	evalOpts = append(evalOpts, ruleeval.WithObserver(obs))

	if !r.static && !r.opts.noCache {
		if store, closeStore := r.openEvalCache(ctx); store != nil {
			defer closeStore()
			evalOpts = append(evalOpts, ruleeval.WithCache(store))
		}
	} else {
		r.verbosef("cache: disabled")
	}

	// The recorder tells, by entity and rule, which rules the provider
	// judged (SPCFGFAIL-003). A static run builds no provider.
	rec := newVerdictRecorder()
	rec.dropPartial = true
	obs.rec = rec
	provider := r.provider
	if provider != nil {
		provider = wrapRecording(provider, rec)
	}
	evaluator, err := ruleeval.New(provider, evalOpts...)
	if err != nil {
		return r.fail(exitConfig, fmt.Errorf("initializing evaluator: %w", err))
	}

	if !r.static {
		evaluateOn := fmt.Sprint(ruleeval.DefaultEvaluateStates) + " (default)"
		if r.evaluateOn != nil {
			evaluateOn = fmt.Sprint(r.evaluateOn)
		}
		r.verbosef("evaluator: %s model=%s effort=%s fail_on=%v evaluate_on=%s",
			r.providerName, r.model, orDefault(r.effort, "default"), r.failOn, evaluateOn)
	}

	res := evaluator.Evaluate(ctx, r.inputs, r.diff)
	usage := evaluator.Usage()

	if unavailable := obs.unavailableErr(); unavailable != nil {
		return r.fail(exitUnavailable, fmt.Errorf("provider %q unavailable: %w", r.providerName, unavailable))
	}
	// A provider that answered nothing at all is as unavailable as one that
	// refused the connection: the per-rule RE002 warnings would otherwise
	// leave the check green with no rule evaluated.
	if calls, failed, first := obs.failures(); calls > 0 && failed == calls {
		return r.fail(exitUnavailable, fmt.Errorf("provider %q failed every request (%d of %d): %w", r.providerName, failed, calls, first))
	}

	if !r.static && strings.TrimSpace(r.diff) != "" {
		res.Diagnostics = failUnjudged(res.Diagnostics, unjudgedFailOn(r.inputs, r.failOn, r.evaluateOn, rec, obs.cacheHits()), r.inputs)
	}

	hits, misses, calls, skipped := obs.counts()
	if !r.static {
		r.verbosef("rules: %d loaded, %d skipped by evaluate_on, %d not applicable by scope, cache hits %d, misses %d, provider calls %d",
			len(r.inputs), skipped, obs.outOfScopeCount(), hits, misses, calls)
		r.verbosef("usage: %d request(s), %d input / %d output tokens, cache read %d / write %d",
			usage.Requests, usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens)
	}

	diags := append(append([]result.Diagnostic(nil), r.notices...), res.Diagnostics...)
	code := exitOK
	violations := len(res.Errors())
	if violations > 0 {
		code = exitViolations
	}
	out := r.output(code, diags)
	if !r.static && usage.Requests > 0 {
		out.Usage = &usage
	}

	switch r.opts.format {
	case formatJSON:
		if err := r.writeJSONOutput(&out); err != nil {
			// Not 1: that means a rule was violated.
			return withExitCode(exitOutput, err)
		}
	case formatGitHub:
		writeGitHubAnnotations(r.out, diags)
		writeln(r.out, r.summaryLine(&out))
		if err := appendGitHubStepSummary(os.Getenv("GITHUB_STEP_SUMMARY"), &out); err != nil {
			writeWarning(r.errOut, "writing GITHUB_STEP_SUMMARY: %v", err)
		}
	default:
		outputDiagnostics(r.out, &result.Result{Diagnostics: withLineInPath(diags)}, r.opts.explain)
		writeln(r.out, brandStyle.Render(r.summaryLine(&out)))
	}

	if violations > 0 {
		return withExitCode(exitViolations, fmt.Errorf("check found %d violation(s) of rules in fail_on states", violations))
	}
	return nil
}

func (r *checkRun) output(code int, diags []result.Diagnostic) checkOutput {
	out := checkOutput{
		OK:              code == exitOK,
		ExitCode:        code,
		StaticOnly:      r.static,
		RuleCount:       len(r.inputs),
		StandardSkipped: len(r.inputs) - len(evaluableInputs(r.inputs)),
		SourceCount:     len(r.entries),
		CoreVersion:     r.coreTag,
		CorePinned:      r.corePinned,
		Diagnostics:     explainDiagnostics(diags, r.opts.explain),
	}
	if !r.static {
		out.Provider = r.providerName
		out.Model = r.model
		out.Effort = r.effort
		if r.diffSource.Kind != "" {
			out.Diff = r.diffSource.String()
		}
	}
	return out
}

// evaluableInputs returns the inputs the evaluator may send to a provider:
// all but a Standard Realm's rules (STDRLM-011).
func evaluableInputs(inputs []ruleeval.RuleInput) []ruleeval.RuleInput {
	var out []ruleeval.RuleInput
	for i := range inputs {
		if inputs[i].RealmKind != entity.KindStandard {
			out = append(out, inputs[i])
		}
	}
	return out
}

func (r *checkRun) summaryLine(out *checkOutput) string {
	s := fmt.Sprintf("Checked %d rule(s) from %d source(s)", out.RuleCount, out.SourceCount)
	if out.CoreVersion != "" {
		// The pin is the config's: escaped here, raw in the JSON.
		s += fmt.Sprintf(", core %s (--core-version; the config pins %s)", printableText(out.CoreVersion), printableText(out.CorePinned))
	}
	if out.StandardSkipped > 0 {
		s += fmt.Sprintf(", %d of a Standard Realm not evaluated", out.StandardSkipped)
	}
	if out.StaticOnly {
		return s + " (static-only)"
	}
	return s + fmt.Sprintf(" with %s/%s against %s", out.Provider, out.Model, out.Diff)
}

func (r *checkRun) writeJSONOutput(out *checkOutput) error {
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling output: %w", err)
	}
	if _, err := r.out.Write(append(printableJSON(data), '\n')); err != nil {
		return fmt.Errorf("writing JSON output: %w", err)
	}
	return nil
}

// logCoreVersion tells, under --verbose, the core release --core-version set
// and the pin it replaced, which the repository wrote: escaped.
func (r *checkRun) logCoreVersion() {
	r.verbosef("core: %s for this run (--core-version), in place of %s", printableText(r.coreTag), printableText(r.corePinned))
}

// verbosef writes a diagnostic line to stderr. Values may come from the
// repository config (effort, fail_on, model…) and the runner parses stderr
// for `::` workflow commands too, so control characters are neutralised.
func (r *checkRun) verbosef(format string, args ...any) {
	if r.opts.verbose {
		_, _ = fmt.Fprintf(r.errOut, "strspc check: %s\n", sanitizeLine(fmt.Sprintf(format, args...)))
	}
}

// sanitizeLine replaces control characters (including CR/LF) with spaces so
// the result stays a single log line.
func sanitizeLine(s string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, s)
}

// withLineInPath copies diags, folding Line into Path ("file:line") so the
// shared text renderer shows evidence locations.
func withLineInPath(diags []result.Diagnostic) []result.Diagnostic {
	out := make([]result.Diagnostic, len(diags))
	for i, d := range diags {
		if d.Path != "" && d.Line > 0 {
			d.Path = fmt.Sprintf("%s:%d", d.Path, d.Line)
		}
		out[i] = d
	}
	return out
}

// unjudgedFailOn returns the inputs in a state of both fail_on and
// evaluate_on that the evaluator sent and that got no verdict: an error, no
// response, no verdict in a batch, one ruleeval doesn't know, or a group
// never reached. Each counts as violated (SPCFGFAIL-003). It reads what was
// sent and judged from rec, by entity and rule. An input never sent was
// served from the cache only if every input of its rule ID that wasn't sent
// was: the cache reports hits by rule ID alone, and a rule ID is unique
// within its Realm only, so a hit can't tell which of two inputs it was
// for. Short of a hit for each, all of them count as unjudged. Inputs of a
// Standard Realm are not sent (STDRLM-011), nor are any when the run is
// static or the diff is empty; the caller checks those.
func unjudgedFailOn(inputs []ruleeval.RuleInput, failOn, evaluateOn []string, rec *verdictRecorder, hits map[string]int) []ruleeval.RuleInput {
	evaluated := effectiveEvaluateOn(evaluateOn)
	planned := func(in *ruleeval.RuleInput) bool {
		return in.RealmKind != entity.KindStandard && slices.Contains(evaluated, in.EnforcedState())
	}
	unsent := map[string]int{} // planned inputs not sent, by rule ID
	for i := range inputs {
		in := &inputs[i]
		if _, sent := rec.wasJudged(in.EntityID, in.Rule.ID); planned(in) && !sent {
			unsent[in.Rule.ID]++
		}
	}
	var out []ruleeval.RuleInput
	for i := range inputs {
		in := &inputs[i]
		if !planned(in) || !slices.Contains(failOn, in.EnforcedState()) {
			continue
		}
		judged, sent := rec.wasJudged(in.EntityID, in.Rule.ID)
		if judged || (!sent && hits[in.Rule.ID] >= unsent[in.Rule.ID]) {
			continue
		}
		out = append(out, *in)
	}
	return out
}

// unjudgedMark ends the message of a diagnostic failUnjudged made an error.
const unjudgedMark = " (no result for a rule in a fail_on state counts as violated: SPCFGFAIL-003)"

// failUnjudged makes sure each input of unjudged fails the check
// (SPCFGFAIL-003). The decision is unjudged's, made from what the provider
// returned; the messages only say which diagnostic to raise rather than
// repeat. strspc-manager's RE002 (provider failed) and RE008 (run stopped)
// for a rule name its rule ID alone, so they stand for an unjudged input only
// when no other input of inputs has that ID: such a diagnostic is made an
// error if it is a warning, and one already an error is kept as is. Either
// way the input gets no second RE002. The entity-wide RE002 of an entity with
// an unjudged rule is raised too. Each unjudged input that no diagnostic of
// its own stands for gets an error naming its entity.
//
// strspc-manager already makes RE002 and RE008 errors for a rule in fail_on,
// and the recorder drops the verdicts that clear a rule in a batch that
// reported a partial failure before the manager sees them, so it reports
// those rules too. What this adds is the entity: which input of a rule ID
// shared by two Realms got no result, and the entity-wide RE002 of an entity
// with an unjudged rule made an error. It also keeps an unjudged rule failing
// should the manager's diagnostics change.
func failUnjudged(diags []result.Diagnostic, unjudged, inputs []ruleeval.RuleInput) []result.Diagnostic {
	if len(unjudged) == 0 {
		return diags
	}
	byID := map[string]int{}
	for i := range inputs {
		byID[inputs[i].Rule.ID]++
	}
	sole := map[string]ruleKey{} // unjudged rules whose ID no other input has
	entities := map[string]bool{}
	for i := range unjudged {
		in := &unjudged[i]
		if byID[in.Rule.ID] <= 1 {
			sole[in.Rule.ID] = ruleKey{in.EntityID, in.Rule.ID}
		}
		entities[in.EntityID] = true
	}
	// raise makes d an error; one already an error is left as it is, as
	// strspc-manager made it one for the same reason.
	raise := func(d *result.Diagnostic) {
		if d.Severity != result.Error {
			d.Severity = result.Error
			d.Message += unjudgedMark
		}
	}
	raised := map[ruleKey]bool{}
	for i := range diags {
		d := &diags[i]
		var rulePrefix string
		switch d.Code {
		case ruleeval.CodeProviderError:
			rulePrefix = "evaluation failed for rule %s: "
		case ruleeval.CodeRunStopped:
			rulePrefix = "rule %s not evaluated: "
		default:
			continue
		}
		for id, k := range sole {
			if strings.HasPrefix(d.Message, fmt.Sprintf(rulePrefix, id)) {
				raise(d)
				raised[k] = true
			}
		}
		if d.Code != ruleeval.CodeProviderError {
			continue
		}
		for id := range entities {
			if strings.HasPrefix(d.Message, "evaluation incomplete for entity "+id+": ") {
				raise(d)
			}
		}
	}
	for i := range unjudged {
		in := &unjudged[i]
		k := ruleKey{in.EntityID, in.Rule.ID}
		if raised[k] {
			continue
		}
		raised[k] = true
		diags = append(diags, result.Diagnostic{
			Module:   "rule-eval",
			Code:     ruleeval.CodeProviderError,
			Severity: result.Error,
			Message:  fmt.Sprintf("rule %s of entity %s, in state %s, got no result from the provider", in.Rule.ID, in.EntityID, in.EnforcedState()) + unjudgedMark,
		})
	}
	return diags
}

// checkObserver counts evaluator events and detects a provider that became
// unavailable mid-run. The evaluator itself reports only per-rule
// diagnostics: RE002 for a rule the provider failed, and RE008 for a rule left
// unjudged when the run stopped, as when the observer cancels it.
// Groups are evaluated concurrently, so every field is guarded.
type checkObserver struct {
	mu          sync.Mutex
	hits        int
	misses      int
	calls       int
	failed      int   // provider calls that returned an error (cancellation excluded)
	firstErr    error // the first such error, for the exit message
	skipped     int
	outOfScope  int            // rules not_applicable by scope, decided without the provider
	hitRules    map[string]int // cache hits, by rule ID
	unavailable error
	cancel      context.CancelFunc
	// rec, when set, records the verdict of a rule decided out of scope
	// (EventOutOfScope) as the provider's verdicts are recorded: it was
	// judged, though never sent.
	rec *verdictRecorder
}

func (o *checkObserver) Observe(ev ruleeval.Event) { //nolint:gocritic // signature fixed by ruleeval.Observer
	o.mu.Lock()
	defer o.mu.Unlock()
	switch ev.Kind {
	case ruleeval.EventCacheHit:
		o.hits++
		if o.hitRules == nil {
			o.hitRules = map[string]int{}
		}
		o.hitRules[ev.RuleID]++
	case ruleeval.EventCacheMiss:
		o.misses++
	case ruleeval.EventSkipped:
		o.skipped++
	case ruleeval.EventOutOfScope:
		// A rule of a local source the subject touches nowhere under its
		// directory: not_applicable, with no request (SPCFGSRC-005).
		o.outOfScope++
		if o.rec != nil {
			o.rec.recordDecided(ev.EntityID, ev.RuleID, ev.Response)
		}
	case ruleeval.EventProviderCall:
		o.calls++
		// Only a cancellation is excluded: the observer itself cancels the
		// run after a first unavailable error. A deadline is a real failure,
		// since a per-request timeout can expire while the run continues.
		if ev.Err != nil && !errors.Is(ev.Err, context.Canceled) {
			o.failed++
			if o.firstErr == nil {
				o.firstErr = ev.Err
			}
		}
		if ev.Err != nil && isUnavailable(ev.Err) && o.unavailable == nil {
			o.unavailable = ev.Err
			if o.cancel != nil {
				o.cancel() // no point sending the remaining groups
			}
		}
	case ruleeval.EventCacheError:
		// surfaced through verbose counts only; the evaluator continues
	}
}

// isUnavailable reports whether a provider error means the endpoint cannot
// be used at all: an explicit ruleeval.ErrUnavailable, or a transport
// failure (connection refused, DNS, timeout) that the Claude provider wraps
// without that sentinel. Cancellations are excluded: the observer itself
// cancels the context once a first failure is recorded.
func isUnavailable(err error) bool {
	if errors.Is(err, ruleeval.ErrUnavailable) {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var urlErr *url.Error
	var netErr net.Error
	return errors.As(err, &urlErr) || errors.As(err, &netErr)
}

// rejectControlChars refuses repository-controlled values that could smuggle
// a line break into stdout, where GitHub parses `::` workflow commands, or an
// escape sequence into a terminal. Invalid UTF-8 is refused too: a lone 0x9b
// byte decodes to U+FFFD, not a control character, but a terminal may still
// treat it as one.
func rejectControlChars(field, value string) error {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return fmt.Errorf("%s contains a control character or invalid UTF-8 (%q)", field, value)
	}
	return nil
}

func (o *checkObserver) unavailableErr() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.unavailable
}

// failures reports how many provider calls were made, how many returned an
// error, and the first error.
func (o *checkObserver) failures() (calls, failed int, first error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls, o.failed, o.firstErr
}

// cacheHits returns the cache hits by rule ID.
func (o *checkObserver) cacheHits() map[string]int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return maps.Clone(o.hitRules)
}

func (o *checkObserver) counts() (hits, misses, calls, skipped int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.hits, o.misses, o.calls, o.skipped
}

// outOfScopeCount returns how many rules were not_applicable by scope.
func (o *checkObserver) outOfScopeCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.outOfScope
}

// stateNameToCode maps the long lifecycle state names to their single-letter
// codes (entity.State*). config.v1 refuses names in fail_on and evaluate_on,
// so from the config only a looser schema lets one through; flags such as
// rule show --state still accept them.
var stateNameToCode = map[string]string{
	"draft":       entity.StateDraft,
	"abandoned":   entity.StateAbandoned,
	"published":   entity.StatePublished,
	"implemented": entity.StateImplemented,
	"retired":     entity.StateRetired,
	"terminated":  entity.StateTerminated,
}

// allStateCodes and allStateNames list the accepted spellings, in lifecycle
// order, for error messages.
var (
	allStateCodes = []string{entity.StateDraft, entity.StateAbandoned, entity.StatePublished, entity.StateImplemented, entity.StateRetired, entity.StateTerminated}
	allStateNames = []string{"draft", "abandoned", "published", "implemented", "retired", "terminated"}
)

// normalizeStateCodes converts human-readable state names (e.g. "implemented")
// and lower-case codes to the canonical single-letter codes. Values it does
// not recognise are passed through unchanged for validateStateCodes to reject.
func normalizeStateCodes(states []string) []string {
	out := make([]string, len(states))
	for i, s := range states {
		s = strings.TrimSpace(s)
		if code, ok := stateNameToCode[strings.ToLower(s)]; ok {
			out[i] = code
		} else if len(s) == 1 {
			out[i] = strings.ToUpper(s)
		} else {
			out[i] = s
		}
	}
	return out
}

// validateStateCodes rejects lifecycle state codes that entity does not
// recognise, so a misspelt fail_on or evaluate_on entry is a configuration
// error (SPCFG-007) rather than a condition that silently never fails.
func validateStateCodes(field string, codes []string) error {
	for _, c := range codes {
		if !entity.IsValidState(c) {
			return fmt.Errorf("invalid %s state %q in .strspc/config.yaml: allowed codes are %s (or %s)",
				field, c, strings.Join(allStateCodes, ", "), strings.Join(allStateNames, ", "))
		}
	}
	return nil
}

// effectiveEvaluateOn returns the lifecycle states a run evaluates:
// evaluateOn, or ruleeval.DefaultEvaluateStates when the key is absent (nil;
// SPCFG-012). An explicit empty list stays empty and evaluates nothing.
func effectiveEvaluateOn(evaluateOn []string) []string {
	if evaluateOn == nil {
		return ruleeval.DefaultEvaluateStates
	}
	return evaluateOn
}

// checkFailOnEvaluated refuses a fail_on state that the effective
// evaluate_on leaves out (SPCFG-013): a violation is found only by
// evaluating the rule, so such a state could never fail a run. Both lists
// hold normalized, valid codes. The message names every missing state and
// both lists in lifecycle order; with one state missing it reads as
// ruleeval.New's.
func checkFailOnEvaluated(failOn, evaluateOn []string) error {
	evaluated := effectiveEvaluateOn(evaluateOn)
	var missing []string
	for _, s := range allStateCodes {
		if slices.Contains(failOn, s) && !slices.Contains(evaluated, s) {
			missing = append(missing, fmt.Sprintf("%q", s))
		}
	}
	switch len(missing) {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("fail_on state %s is not in evaluate_on, so no violation of it can fail a run (fail_on %v, evaluate_on %v; SPCFG-013)",
			missing[0], lifecycleOrdered(failOn), lifecycleOrdered(evaluated))
	}
	return fmt.Errorf("fail_on states %s are not in evaluate_on, so no violation of them can fail a run (fail_on %v, evaluate_on %v; SPCFG-013)",
		strings.Join(missing, ", "), lifecycleOrdered(failOn), lifecycleOrdered(evaluated))
}

// checkFailOnHasEvaluator refuses a configuration whose fail_on names a
// state and that has no evaluator (SPCFGFAIL-004): no evaluator object, or a
// provider that is null or static-only (SPCFG-014). A violation is found only
// by evaluating a rule, so such a configuration reads as strict and can fail
// on none. It judges the configuration: a --provider or --static-only flag
// changes the run, not what the file says. failOn holds normalized codes.
func checkFailOnHasEvaluator(failOn []string, provider string) error {
	if len(failOn) == 0 || providers.HasEvaluator(provider) {
		return nil
	}
	configured := "null or not set"
	if p := strings.TrimSpace(provider); p != "" {
		configured = fmt.Sprintf("%q", printableText(p))
	}
	return fmt.Errorf("fail_on %v needs an evaluator, but evaluator.provider is %s, so no violation can fail a run (SPCFGFAIL-004, SPCFG-014): set evaluator.provider to %s, or remove fail_on",
		lifecycleOrdered(failOn), configured, aiProviderChoices())
}

// lifecycleOrdered returns the distinct codes of states in lifecycle order.
func lifecycleOrdered(states []string) []string {
	out := []string{}
	for _, s := range allStateCodes {
		if slices.Contains(states, s) {
			out = append(out, s)
		}
	}
	return out
}

// envEvaluatorEndpoint is the environment variable that opts in to a custom
// provider endpoint. Precedence: env > --endpoint > evaluator.endpoint.
const envEvaluatorEndpoint = "STRSPC_EVALUATOR_ENDPOINT"

// resolveEndpoint picks the endpoint of provider. The repository config is
// untrusted input (a PR can edit .strspc/config.yaml), and the API key is
// sent to whatever host the endpoint names, so a config endpoint is
// accepted only where the provider's row allows it (evalProvider.
// configEndpoint: an Anthropic host for claude, loopback for ollama);
// anything else, and any endpoint for a provider without a row, needs an
// explicit opt-in from outside the repo: the environment variable or the
// flag. An opted-in endpoint must still be https, or http to a loopback host
// (SEC-001).
func resolveEndpoint(provider, fromConfig, fromFlag, fromEnv string) (string, error) {
	if e := strings.TrimSpace(fromEnv); e != "" {
		if err := validateHTTPS(e); err != nil {
			return "", fmt.Errorf("%s: %w", envEvaluatorEndpoint, err)
		}
		return e, nil
	}
	if e := strings.TrimSpace(fromFlag); e != "" {
		if err := validateHTTPS(e); err != nil {
			return "", fmt.Errorf("--endpoint: %w", err)
		}
		return e, nil
	}
	cfg := strings.TrimSpace(fromConfig)
	if cfg == "" || strings.EqualFold(cfg, "null") {
		return "", nil
	}
	optIn := fmt.Sprintf("opt in explicitly from outside the repository with %s=<url> or --endpoint <url>", envEvaluatorEndpoint)
	p := lookupEvalProvider(provider)
	if p == nil {
		// Without a row there is no policy, so no config endpoint: the
		// provider is unknown, as strspc-manager would report it.
		return "", fmt.Errorf("evaluator.provider %q is not a known provider (%s)", strings.TrimSpace(provider), providerChoices())
	}
	u, err := url.Parse(cfg)
	if err != nil || u.Hostname() == "" || (p.keyEnv != "" && !isHTTPS(u)) {
		return "", fmt.Errorf("evaluator.endpoint %q is not an https URL", cfg)
	}
	if p.configEndpoint(u) {
		return cfg, nil
	}
	sent := "the API key would be sent to that host"
	if p.keyEnv == "" {
		sent = "the code under evaluation would be sent to that host"
	}
	return "", fmt.Errorf("evaluator.endpoint %q points outside %s: %s; %s", cfg, p.endpointHosts, sent, optIn)
}

func orDefault(s, def string) string {
	if s == "" || s == "[]" {
		return def
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
