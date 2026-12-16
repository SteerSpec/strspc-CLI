package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/realmresolve"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/claude"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/jev"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/prompt"
)

// Verdicts reported by `strspc rule verify`: the provider's three verdicts
// plus unknown, for a rule the provider returned nothing for.
const (
	verifyCompliant     = "compliant"
	verifyViolated      = "violated"
	verifyNotApplicable = "not_applicable"
	verifyUnknown       = "unknown"
)

// verifyOptions collects the flags of `strspc rule verify`.
type verifyOptions struct {
	check    checkOptions // format, provider, model, effort, endpoint, verbose
	project  string
	paths    []string
	excludes []string
	dryRun   bool
}

func newRuleVerifyCmd() *cobra.Command {
	var o verifyOptions

	cmd := &cobra.Command{
		Use:   "verify <rule_id>...",
		Short: "(experimental) Check that the current code complies with rules",
		Long: "Audit the current code against rules, not a diff: every tracked file of the working tree\n" +
			"(or of --path, minus --exclude) is sent to the configured AI provider with numbered lines, and\n" +
			"each rule gets a verdict, compliant, violated, not_applicable or unknown, with an explanation\n" +
			"and the lines it rests on. Something a rule requires that no file has is a violation. The rule\n" +
			"files under rules/ and .strspc/config.yaml are read like any other file (SPCFGSRC-004), but for\n" +
			"the files holding the rules being verified, whose text quotes what they forbid. As with check,\n" +
			"the tool state strspc writes under .strspc/ (verified/ and the evaluation cache) and\n" +
			".beads/issues.jsonl are never read, even when --path matches them; nor are untracked, deleted,\n" +
			"symlinked or binary files.\n\n" +
			"This is the check rule promote runs before taking a rule from Published to Implemented.\n\n" +
			"The files read stand for the whole code: --path and --exclude narrow what counts as existing,\n" +
			"so excluding tests makes a rule such as \"every command has a test\" fail. A tree too large\n" +
			"for one request is read in parts that collect what each file holds for each rule, then every\n" +
			"rule is judged on all of it. What each file holds is kept in .strspc/cache.db (unless\n" +
			"--no-cache), so a rerun reads only the files that changed.\n\n" +
			"Experimental (GH #291). Use --dry-run first: it reports the size of the run without calling\n" +
			"the provider or needing an API key.\n\n" +
			"Exit codes: 0 every rule compliant or not applicable, 1 a rule violated or left unknown,\n" +
			"2 configuration or rule resolution error, 3 AI provider unavailable, 4 the JSON report could\n" +
			"not be written. A run that already failed keeps its own exit code even if the report cannot\n" +
			"be written either (CMD-008).",
		Example: "  strspc rule verify CMD-008 --dry-run\n" +
			"  strspc rule verify CMD-008 CMD-010 --path src/cmd --exclude '**/*_test.go' --effort high",
		Args:          cobra.MinimumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerify(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), args, &o)
		},
	}

	f := cmd.Flags()
	addVerifyFlags(f, &o)
	f.StringVar(&o.check.format, "format", formatHuman, "output format: human|json")
	f.BoolVar(&o.dryRun, "dry-run", false, "report the size of the run without calling the provider")
	return cmd
}

// addVerifyFlags registers the flags that choose what a verify run reads
// and how it judges it, shared by rule verify and the gate of rule promote.
func addVerifyFlags(f *pflag.FlagSet, o *verifyOptions) {
	f.StringVar(&o.project, "project", ".", "project directory holding .strspc/config.yaml")
	f.StringArrayVar(&o.paths, "path", nil, "only read tracked files matching this glob, relative to the project (repeatable)")
	f.StringArrayVar(&o.excludes, "exclude", nil, "skip tracked files matching this glob, relative to the project (repeatable), e.g. '**/*_test.go'")
	f.StringVar(&o.check.provider, "provider", "", "AI provider (overrides evaluator.provider): "+strings.Join(aiProviderNames(), "|")+experimentalNote())
	f.StringVar(&o.check.model, "model", "", "model identifier (overrides evaluator.model)")
	f.StringVar(&o.check.effort, "effort", "", effortChoices)
	f.StringVar(&o.check.endpoint, "endpoint", "", endpointFlagHelp)
	f.BoolVar(&o.check.verbose, "verbose", false, "print resolution and usage details to stderr")
	f.BoolVar(&o.check.noCache, "no-cache", false, "do not read or write the evaluation cache (.strspc/cache.db)")
}

// verifyRule is the outcome for one requested rule.
type verifyRule struct {
	ID          string           `json:"id"`
	State       string           `json:"state"`
	Verdict     string           `json:"verdict"`
	Explanation string           `json:"explanation,omitempty"`
	Confidence  float64          `json:"confidence,omitempty"`
	Evidence    []verifyEvidence `json:"evidence,omitempty"`
	// body and revision are the rule's as judged, as the configured
	// sources hold it.
	body     string
	revision int
}

// verifyEvidence is a provider-cited location. LineConfirmed reports that
// the excerpt was found in the file as sent, at Line; otherwise Line is the
// model's own reading of the line numbers it was shown.
type verifyEvidence struct {
	ruleeval.Location
	LineConfirmed bool `json:"line_confirmed"`
	// ReportedLine is the model's line when it was corrected.
	ReportedLine int `json:"reported_line,omitempty"`
}

// verifyEstimate sizes a run before it is sent. EstRequests is an upper
// bound on a cold cache: a tree that fits one request costs one verdict
// request per rule group and at most one detail request per rule; a larger
// one, one request per part and rule group to collect findings, then one
// per rule group to judge them.
type verifyEstimate struct {
	Files           int            `json:"files"`
	Bytes           int            `json:"bytes"`
	BytesByDir      map[string]int `json:"bytes_by_dir"`
	EstInputTokens  int            `json:"est_input_tokens"`
	EstParts        int            `json:"est_parts"`
	RuleGroups      int            `json:"rule_groups"`
	EstRequests     int            `json:"est_requests"`
	PerRequestLimit int            `json:"per_request_input_tokens"`
	// Triage, with evaluator.triage set: one triage request per rule group,
	// each carrying the file set, and its input cost, apart from the
	// provider's.
	Triage               string  `json:"triage,omitempty"`
	EstTriageInputTokens int     `json:"est_triage_input_tokens,omitempty"`
	EstTriageCostUSD     float64 `json:"est_triage_cost_usd,omitempty"`
	// NoEstimate says why the requests aren't estimated: the planning above
	// is the Claude provider's, so another provider gets the sizes only.
	// Parts, groups, requests and the per-request limit are then 0.
	NoEstimate string `json:"no_estimate,omitempty"`
}

// dropRequestEstimate leaves only the sizes of e for provider, which strspc
// can't plan requests for: the plan is the Claude provider's.
func (e *verifyEstimate) dropRequestEstimate(provider string) {
	e.EstParts, e.RuleGroups, e.EstRequests, e.PerRequestLimit = 0, 0, 0, 0
	e.NoEstimate = fmt.Sprintf("no request or cost estimate for %s: strspc plans requests as the Claude provider does", provider)
}

// addTriage adds to e the triage evaluator's input: the file set, read at
// jev.BytesPerToken, once for each rule group, priced at jevInputUSDPerMTok.
// It is a lower bound: the probes for violated rules are left out.
func (e *verifyEstimate) addTriage(t *triageConfig) {
	if t == nil {
		return
	}
	e.Triage = t.describe()
	e.EstTriageInputTokens = (e.Bytes + jev.BytesPerToken - 1) / jev.BytesPerToken * max(e.RuleGroups, 1)
	e.EstTriageCostUSD = float64(e.EstTriageInputTokens) * jevInputUSDPerMTok / 1e6
}

// verifyOutput is the JSON report of a verify run.
type verifyOutput struct {
	OK       bool   `json:"ok"`
	ExitCode int    `json:"exit_code"`
	DryRun   bool   `json:"dry_run,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// AuditPrompt is the provider's audit prompt version.
	AuditPrompt string `json:"audit_prompt,omitempty"`
	Scope       string `json:"scope"`
	// FilesHash identifies the file set read (ruleeval.FilesHash): the
	// same hash means the same files with the same content.
	FilesHash   string                `json:"files_hash,omitempty"`
	Skipped     []skippedFile         `json:"skipped,omitempty"`
	Estimate    verifyEstimate        `json:"estimate"`
	Usage       *ruleeval.Usage       `json:"usage,omitempty"`
	Rules       []verifyRule          `json:"rules"`
	Diagnostics []explainedDiagnostic `json:"diagnostics"`
	Error       string                `json:"error,omitempty"`
}

// verifyRun is a check run that audits a file set instead of a diff.
type verifyRun struct {
	*checkRun
	files   []ruleeval.File
	skipped []skippedFile
	// capture keeps the report in report instead of printing it.
	capture bool
	report  *verifyOutput
}

func runVerify(ctx context.Context, out, errOut io.Writer, ids []string, o *verifyOptions) error {
	r := &verifyRun{checkRun: &checkRun{ctx: ctx, out: out, errOut: errOut, cwd: o.project, opts: o.check}}
	return r.run(ids, o)
}

// verifyRules runs rule verify for ids without printing its report. It
// returns the report and the error matching its exit code, as rule verify
// would exit. A failed run's report carries no rules, and none at all comes
// back for an error that already carries its exit code.
func verifyRules(ctx context.Context, errOut io.Writer, ids []string, o *verifyOptions) (*verifyOutput, error) {
	opts := o.check
	opts.format = formatJSON // the report is kept, never printed
	r := &verifyRun{checkRun: &checkRun{ctx: ctx, out: io.Discard, errOut: errOut, cwd: o.project, opts: opts}, capture: true}
	err := r.run(ids, &verifyOptions{check: opts, project: o.project, paths: o.paths, excludes: o.excludes})
	return r.report, err
}

func (r *verifyRun) run(ids []string, o *verifyOptions) error {
	if o.check.format != formatHuman && o.check.format != formatJSON {
		return withExitCode(exitConfig, fmt.Errorf("invalid --format %q: must be human or json", o.check.format))
	}
	// fail() renders JSON for check's report shape; verify reports its own,
	// so phases report through r.verifyFail instead.
	if err := r.loadConfig(); err != nil {
		return r.verifyFail(exitConfig, err)
	}
	if o.dryRun {
		// No provider is built, but the configuration is judged as the real
		// run judges it: a triage it would refuse exits 2 here too, and the
		// estimate counts triage only when it would run.
		name := r.cfg.Evaluator.Provider
		if r.opts.provider != "" {
			name = flagProviderName(r.opts.provider)
		}
		r.static = r.opts.staticOnly || !providers.HasEvaluator(name)
		if !r.opts.staticOnly {
			if err := checkTriage(r.cfg.Evaluator.Triage, name); err != nil {
				return r.verifyFail(exitConfig, err)
			}
		}
		if !r.static {
			if err := checkProviderName(name); err != nil {
				return r.verifyFail(exitConfig, err)
			}
			r.providerName = strings.TrimSpace(name) // for the estimate
		}
	} else {
		code, err := r.buildProvider()
		if err != nil {
			return r.verifyFail(code, err)
		}
		if r.static {
			return r.verifyFail(exitConfig, fmt.Errorf("rule verify needs an AI provider: evaluator.provider is null (or --static-only); set it to %s or pass --provider %s", aiProviderChoices(), defaultEvalProvider))
		}
	}
	if err := r.resolveSources(); err != nil {
		return r.verifyFail(exitConfig, err)
	}
	if err := r.validateRuleSchemas(); err != nil {
		return r.verifyFail(exitConfig, err)
	}
	// The tree first: buildInputs labels sources relative to r.repoDir, the
	// base the file paths use, so local rules stay scoped to their directory.
	if err := r.collectVerifyTree(o.paths, o.excludes); err != nil {
		return r.verifyFail(exitConfig, err)
	}
	// verify judges the named rules whatever evaluate_on says, and
	// buildInputs passes evaluate_on to inherit.Effective, which filters an
	// inheriting entity's own rules by it. nil takes inherit's defaults (D,
	// P, I) rather than every state: a Retired override must not keep hiding
	// the inherited rule it replaced.
	r.evaluateOn = nil
	r.buildInputs()
	selected, err := selectVerifyInputs(r.inputs, ids)
	if err != nil {
		return r.verifyFail(exitConfig, err)
	}
	r.dropVerifiedRuleFiles(selected) // before grouping, which replaces each entity ID
	r.inputs = oneVerifyGroup(selected)
	est := estimateVerify(r.files, evaluableInputs(r.inputs), maxRulesPerRequest(r.provider))
	if !r.static {
		est.addTriage(r.cfg.Evaluator.Triage)
		if p := lookupEvalProvider(r.providerName); p != nil && p.name != "claude" {
			est.dropRequestEstimate(p.name)
		}
	}

	if o.dryRun {
		vo := r.verifyOutput(exitOK, &est, nil)
		vo.DryRun = true
		return r.writeVerify(&vo, nil)
	}
	return r.runVerifyEvaluation(&est)
}

// dropVerifiedRuleFiles leaves out of r.files the entity files that hold the
// rules being verified: those of their entities and, for an inherited rule,
// of its owner. A rule's body and Notes quote what the rule forbids, and an
// audit reads a file as code, with no Edited context to tell the two apart,
// so the rule's own file could count as a violation of it. The other rule
// files are read, so a rule about rule files is still verified on them.
//
// It reads inputs as selected, before oneVerifyGroup replaces each entity ID:
// an own rule's EntityID is its entity's bare EUID, and an inherited rule's
// Owner is its owner's qualified ID (<realm-id>:<EUID>), found in the source
// realms or in the dependencies they resolve.
func (r *verifyRun) dropVerifiedRuleFiles(inputs []ruleeval.RuleInput) {
	drop := map[string]bool{}
	add := func(p string) {
		if rel, err := repoRelativeFile(r.repoDir, p); err == nil {
			drop[rel] = true
		}
	}
	for i := range inputs {
		in := &inputs[i]
		if in.Owner == "" {
			// An EUID is unique within its realm only: the file is the
			// one of the input's own source, by the label buildInputs gave.
			for _, p := range r.sourceEntityFiles(in.Source, in.EntityID) {
				add(p)
			}
			continue
		}
		realmID, euid, ok := strings.Cut(in.Owner, ":")
		if !ok {
			realmID, euid = "", in.Owner
		}
		for _, p := range r.entityFiles(realmID, euid) {
			add(p)
		}
	}
	if len(drop) == 0 {
		return
	}
	kept := r.files[:0]
	for _, f := range r.files {
		if drop[f.Path] {
			r.verbosef("tree: %s left out: it holds a rule being verified", f.Path)
			continue
		}
		kept = append(kept, f)
	}
	r.files = kept
}

// sourceEntityFiles returns the files of the local source labelled label
// (sourceLabel, as buildInputs labels a RuleInput's Source) that hold the
// entity euid.
func (r *verifyRun) sourceEntityFiles(label, euid string) []string {
	base := r.repoDir
	if base == "" {
		base = r.cwd
	}
	var out []string
	one := map[string]bool{euid: true}
	for _, rf := range r.resolved {
		if isLocalSource(rf.Origin.Source) && r.sourceLabel(rf, base) == label && entityTreeHolds(rf.File, one) {
			out = append(out, rf.Path)
		}
	}
	return out
}

// entityFiles returns the files that hold the entity euid of the realm
// realmID: in the local sources whose realm is the source realm's ID, and in
// the sub-realms and dependencies the source realms resolve. An entity of a
// sub-realm is under its tree's realm ID.
func (r *verifyRun) entityFiles(realmID, euid string) []string {
	var out []string
	one := map[string]bool{euid: true}
	for _, rf := range r.resolved {
		if !isLocalSource(rf.Origin.Source) || (realmID != "" && r.sourceRealms[rf.Origin.Source] != realmID) {
			continue
		}
		if entityTreeHolds(rf.File, one) {
			out = append(out, rf.Path)
		}
	}
	if realmID == "" {
		return out
	}
	var walk func(realms []*realmresolve.ResolvedRealm)
	walk = func(realms []*realmresolve.ResolvedRealm) {
		for _, rr := range realms {
			if rr == nil || rr.Realm == nil {
				continue
			}
			if rr.Realm.Realm.ID == realmID {
				if p, ok := rr.EUIDs[euid]; ok {
					out = append(out, p)
				}
			}
			walk(rr.Dependencies)
		}
	}
	for _, t := range r.realmTrees {
		if t == nil || t.resolved == nil {
			continue
		}
		walk(t.resolved.Dependencies)
		if t.manifest != nil && t.manifest.Realm.ID == realmID {
			for _, sub := range t.resolved.SubRealms {
				if p, ok := sub.EUIDs[euid]; ok {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// entityTreeHolds reports whether f, or one of its sub-entities, is one of
// the entities ids names.
func entityTreeHolds(f *entity.File, ids map[string]bool) bool {
	if f == nil {
		return false
	}
	if ids[f.Entity.ID] {
		return true
	}
	for i := range f.SubEntities {
		if entityTreeHolds(&f.SubEntities[i], ids) {
			return true
		}
	}
	return false
}

// collectVerifyTree reads the tracked files of the project into r.files.
func (r *verifyRun) collectVerifyTree(paths, excludes []string) error {
	repoDir, err := gitRoot(r.cwd)
	if err != nil {
		return err
	}
	r.repoDir = repoDir
	subDir, err := repoRelative(repoDir, r.cwd)
	if err != nil {
		return err
	}
	specs, err := treePathspecs(subDir, paths, excludes)
	if err != nil {
		return err
	}
	r.diffSource = diffSource{Kind: diffFromTree, Ref: treeScope(paths, excludes)}
	r.files, r.skipped, err = collectTreeFiles(r.ctx, repoDir, subDir, specs)
	if err != nil {
		return err
	}
	for _, s := range r.skipped {
		r.verbosef("tree: skipped %s (%s)", s.Path, s.Reason)
	}
	if len(r.files) == 0 {
		if len(r.skipped) > 0 {
			return fmt.Errorf("no tracked text files to verify in %s: %d tracked file(s) skipped (%s; see --verbose or the JSON report)",
				r.diffSource, len(r.skipped), skipReasons)
		}
		return fmt.Errorf("no tracked text files to verify in %s", r.diffSource)
	}
	r.verbosef("tree: %s (%d file(s), %d skipped)", r.diffSource, len(r.files), len(r.skipped))
	return nil
}

// treeScope describes the files a verify run reads, e.g. "tracked files
// under src excluding **/*_test.go".
func treeScope(paths, excludes []string) string {
	s := "all tracked files"
	if len(paths) > 0 {
		s = "tracked files under " + strings.Join(paths, ", ")
	}
	if len(excludes) > 0 {
		s += " excluding " + strings.Join(excludes, ", ")
	}
	return s
}

// selectVerifyInputs keeps the inputs whose rule ID is in ids (matched
// case-insensitively). Every requested ID must resolve.
func selectVerifyInputs(inputs []ruleeval.RuleInput, ids []string) ([]ruleeval.RuleInput, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[strings.ToUpper(strings.TrimSpace(id))] = true
	}
	var out []ruleeval.RuleInput
	found := make(map[string]bool, len(ids))
	for i := range inputs {
		id := strings.ToUpper(inputs[i].Rule.ID)
		if want[id] && !found[id] {
			found[id] = true
			out = append(out, inputs[i])
		}
	}
	var missing []string
	for id := range want {
		if !found[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("rule(s) not found in the configured sources: %s", strings.Join(missing, ", "))
	}
	return out, nil
}

// verifyGroupID is the EntityID every verified rule is grouped under.
const verifyGroupID = "rule-verify"

// oneVerifyGroup puts every input in a single evaluator group, so each part
// of the tree is sent once with all the rules instead of once per entity:
// groups run concurrently and would each write the same part to the prompt
// cache. The owning entity moves to Owner, which the prompt prints in its
// place ("entity: X"), so the model sees the same rule header.
func oneVerifyGroup(inputs []ruleeval.RuleInput) []ruleeval.RuleInput {
	out := make([]ruleeval.RuleInput, len(inputs))
	for i := range inputs {
		out[i] = inputs[i]
		if out[i].Owner == "" {
			out[i].Owner = out[i].EntityID
		}
		out[i].EntityID = verifyGroupID
	}
	return out
}

// estimateVerify sizes a run the way the Claude provider plans an audit.
// The rules of each entity are packed into groups by the size of their
// rendered rules block and response schema (planVerifyRules), and the
// files, rendered with numbered lines, into parts of the input budget the
// largest group leaves (packVerifyParts). A set that fits one request is
// judged as a diff would be; a larger one is planned again with the
// prompt and schema of an audit in parts.
func estimateVerify(files []ruleeval.File, inputs []ruleeval.RuleInput, maxRules int) verifyEstimate {
	est := verifyEstimate{Files: len(files), BytesByDir: map[string]int{}, PerRequestLimit: claude.DefaultMaxInputTokens}
	sizes := make([]int, len(files))
	for i, f := range files {
		est.Bytes += len(f.Content)
		top, _, found := strings.Cut(f.Path, "/")
		if !found {
			top = "."
		}
		est.BytesByDir[top] += len(f.Content)
		lines := contentLines(f.Content)
		sizes[i] = claude.EstimateTokens(prompt.FileSlice(f.Path, 1, len(lines), lines))
		est.EstInputTokens += sizes[i]
	}

	byEntity := map[string][]ruleeval.RuleInput{}
	var order []string
	for i := range inputs {
		id := inputs[i].EntityID
		if _, ok := byEntity[id]; !ok {
			order = append(order, id)
		}
		byEntity[id] = append(byEntity[id], inputs[i])
	}
	entities := make([][]ruleeval.RuleInput, len(order))
	for i, id := range order {
		entities[i] = byEntity[id]
	}

	groups, budget := planVerifyRules(prompt.AuditSystem(), nil, entities, maxRules)
	est.RuleGroups, est.EstParts = groups, packVerifyParts(sizes, budget)
	if est.EstParts <= 1 {
		est.EstParts = 1
		est.EstRequests = groups + len(inputs) // a verdict request per group, a detail per rule at most
		return est
	}
	// Each part is read once per group to collect findings, then each group
	// is judged on them.
	groups, budget = planVerifyRules(prompt.AuditExtractSystem(), prompt.ExtractSchema, entities, maxRules)
	est.RuleGroups, est.EstParts = groups, packVerifyParts(sizes, budget)
	est.EstRequests = est.EstParts*groups + groups
	return est
}

// maxRulesPerRequest is the most rules one request of p carries, as p
// reports it (ruleeval.RuleGrouper); the Claude provider's default when p
// doesn't report it, or isn't built yet (--dry-run). The provider may still
// split a group further, on its token budget or when the API refuses a
// group's output schema as too large, so the estimate is a lower bound on
// groups.
func maxRulesPerRequest(p ruleeval.Provider) int {
	if g, ok := p.(ruleeval.RuleGrouper); ok && g.MaxRulesPerRequest() > 0 {
		return g.MaxRulesPerRequest()
	}
	return claude.DefaultMaxRulesPerRequest
}

// verifyOverheadTokens mirrors the Claude provider's reserve for message
// framing.
const verifyOverheadTokens = 256

// planVerifyRules mirrors the Claude provider's rule planning for one
// request kind: each entity's rules are packed, in order, into groups of at
// most maxRules whose rendered rules and schema fit half
// the input left after the system prompt. It returns the number of groups
// and the input budget left for files beside the largest. A rule too large
// for any group is sent in none, as the provider reports it unevaluated.
func planVerifyRules(system string, schema func([]string) map[string]any, entities [][]ruleeval.RuleInput, maxRules int) (groups, budget int) {
	available := claude.DefaultMaxInputTokens - claude.EstimateTokens(system) - verifyOverheadTokens
	rulesBudget := available / 2
	schemaCost := func(rules []ruleeval.RuleInput) int {
		if schema == nil {
			return 0
		}
		ids := make([]string, len(rules))
		for i := range rules {
			ids[i] = rules[i].Rule.ID
		}
		s := schema(ids)
		data, err := json.Marshal(s)
		if err != nil {
			// The schemas are maps of strings, slices and maps, which always
			// marshal; should one not, its printed form is about as large,
			// so the estimate never drops its cost.
			return claude.EstimateTokens(fmt.Sprint(s))
		}
		return claude.EstimateTokens(string(data))
	}
	cost := func(rules []ruleeval.RuleInput) int {
		return claude.EstimateTokens(prompt.RulesBlock(rules)) + schemaCost(rules)
	}
	largest := 0
	for _, rules := range entities {
		var cur []ruleeval.RuleInput
		curTokens := 0
		flush := func() {
			if len(cur) > 0 {
				groups++
				largest = max(largest, cost(cur))
				cur, curTokens = nil, 0
			}
		}
		for i := range rules {
			n := cost(rules[i : i+1])
			if n > rulesBudget {
				continue
			}
			if len(cur) >= maxRules || curTokens+n > rulesBudget {
				flush()
			}
			cur = append(cur, rules[i])
			curTokens += n
		}
		flush()
	}
	return groups, available - largest
}

// packVerifyParts counts the parts files of the given rendered sizes fill
// at budget tokens each: a file is kept whole when it fits the part being
// filled, else starts a new one; a file larger than a part is split over
// as many as it needs.
func packVerifyParts(sizes []int, budget int) int {
	budget = max(budget, 1)
	parts, cur := 0, 0
	for _, n := range sizes {
		if n > budget {
			if cur > 0 {
				parts++
			}
			parts += (n + budget - 1) / budget
			cur = 0
			continue
		}
		if cur > 0 && cur+n > budget {
			parts++
			cur = 0
		}
		cur += n
	}
	if cur > 0 {
		parts++
	}
	return parts
}

// contentLines splits a file's content into its lines, as the provider
// numbers them: a final newline ends the last line rather than opening an
// empty one.
func contentLines(content string) []string {
	if content == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(content, "\n"), "\n")
}

// runVerifyEvaluation audits the files and reports one verdict per rule.
func (r *verifyRun) runVerifyEvaluation(est *verifyEstimate) error {
	rec := newVerdictRecorder()
	obs := &checkObserver{rec: rec}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	obs.cancel = cancel

	// Every requested rule is judged whatever its state, and a violation is
	// always reported: verify answers "does the code comply", not "may this
	// change merge". A compliant verdict is detailed too, since it is the
	// evidence a promotion rests on.
	opts := []ruleeval.Option{
		ruleeval.WithFailOn(allStateCodes),
		ruleeval.WithEvaluateStates(allStateCodes),
		ruleeval.WithDetail(ruleeval.DetailCompliant),
		ruleeval.WithConcurrency(3),
		ruleeval.WithObserver(obs),
	}
	if r.opts.noCache {
		r.verbosef("cache: disabled")
	} else if store, closeStore := r.openEvalCache(ctx); store != nil {
		defer closeStore()
		opts = append(opts, ruleeval.WithCache(auditStore{blobs: store}))
	}
	evaluator, err := ruleeval.New(wrapRecording(r.provider, rec), opts...)
	if err != nil {
		return r.verifyFail(exitConfig, fmt.Errorf("initializing evaluator: %w", err))
	}
	r.verbosef("evaluator: %s model=%s effort=%s, %d rule(s), ~%d input tokens in ~%d part(s)",
		r.providerName, r.model, orDefault(r.effort, "default"), len(r.inputs), est.EstInputTokens, est.EstParts)

	res, err := evaluator.Audit(ctx, r.inputs, r.files)
	if errors.Is(err, ruleeval.ErrAuditUnsupported) {
		return r.verifyFail(exitConfig, fmt.Errorf("provider %q cannot audit code as it stands, which rule verify needs", r.providerName))
	}
	if err != nil {
		return r.verifyFail(exitConfig, err)
	}
	usage := evaluator.Usage()
	r.verbosef("usage: %d request(s), %d input / %d output tokens, cache read %d / write %d",
		usage.Requests, usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens)
	if n := obs.outOfScopeCount(); n > 0 {
		r.verbosef("%d rule(s) not applicable by scope, decided without the provider: their local source's directory holds none of the files", n)
	}

	if unavailable := obs.unavailableErr(); unavailable != nil {
		return r.verifyFail(exitUnavailable, fmt.Errorf("provider %q unavailable: %w", r.providerName, unavailable))
	}
	if calls, failed, first := obs.failures(); calls > 0 && failed == calls {
		return r.verifyFail(exitUnavailable, fmt.Errorf("provider %q failed every request (%d of %d): %w", r.providerName, failed, calls, first))
	}

	// RE001 carries nothing the per-rule report lacks; keep the rest.
	var diags []result.Diagnostic
	diags = append(diags, r.notices...)
	for _, d := range res.Diagnostics {
		if d.Code != ruleeval.CodeViolated {
			diags = append(diags, d)
		}
	}

	rules := rec.report(r.inputs)
	relocateEvidence(rules, r.files)
	code := exitOK
	for _, vr := range rules {
		if vr.Verdict == verifyViolated || vr.Verdict == verifyUnknown {
			code = exitViolations
		}
	}
	vo := r.verifyOutput(code, est, diags)
	vo.Rules = rules
	if usage.Requests > 0 {
		vo.Usage = &usage
	}
	return r.writeVerify(&vo, nil)
}

func (r *verifyRun) verifyOutput(code int, est *verifyEstimate, diags []result.Diagnostic) verifyOutput {
	vo := verifyOutput{
		OK:          code == exitOK,
		ExitCode:    code,
		Provider:    r.providerName,
		Model:       r.model,
		Effort:      r.effort,
		Scope:       r.diffSource.String(),
		Skipped:     r.skipped,
		Estimate:    *est,
		Rules:       []verifyRule{},
		Diagnostics: explainDiagnostics(diags, false),
	}
	if len(r.files) > 0 {
		vo.FilesHash = ruleeval.FilesHash(r.files)
	}
	if a, ok := r.provider.(ruleeval.Auditor); ok {
		vo.AuditPrompt = a.AuditPromptVersion()
	}
	if r.provider == nil {
		vo.Provider, vo.Model, vo.Effort = "", "", "" // dry run: nothing was configured
	}
	return vo
}

// writeVerify prints the report, or keeps it when capturing, and returns
// the error matching its exit code. cause is the fatal error, if any.
func (r *verifyRun) writeVerify(vo *verifyOutput, cause error) error {
	switch {
	case r.capture:
		r.report = vo
	case r.opts.format == formatJSON:
		data, err := marshalIndentPrintable(vo)
		if err == nil {
			_, err = r.out.Write(data)
		}
		if err != nil && cause == nil {
			return withExitCode(exitOutput, fmt.Errorf("writing JSON output: %w", err))
		}
	default:
		r.printVerify(vo)
	}
	switch {
	case cause != nil:
		return withExitCode(vo.ExitCode, cause)
	case vo.ExitCode == exitViolations:
		return withExitCode(exitViolations, errors.New("rule verify: a rule is violated or could not be judged"))
	}
	return nil
}

func marshalIndentPrintable(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(printableJSON(data), '\n'), nil
}

// diagsOf unwraps explained diagnostics for the text renderer.
func diagsOf(in []explainedDiagnostic) []result.Diagnostic {
	out := make([]result.Diagnostic, len(in))
	for i := range in {
		out[i] = in[i].Diagnostic
	}
	return out
}

func (r *checkRun) printVerify(vo *verifyOutput) {
	w := r.out
	est := vo.Estimate
	if vo.DryRun || r.opts.verbose {
		// The scope echoes --path and --exclude: neutralise control characters.
		writeln(w, sanitizeLine(fmt.Sprintf("Scope: %s: %d file(s), %d bytes, ~%d input tokens", vo.Scope, est.Files, est.Bytes, est.EstInputTokens)))
		dirs := make([]string, 0, len(est.BytesByDir))
		for d := range est.BytesByDir {
			dirs = append(dirs, d)
		}
		sort.Slice(dirs, func(i, j int) bool { return est.BytesByDir[dirs[i]] > est.BytesByDir[dirs[j]] })
		for _, d := range dirs {
			writeln(w, fmt.Sprintf("  %-24s %9d bytes", sanitizeLine(path.Clean(d)), est.BytesByDir[d]))
		}
		if len(vo.Skipped) > 0 {
			writeln(w, fmt.Sprintf("Skipped: %d tracked file(s) not read (%s; see --verbose or the JSON report)", len(vo.Skipped), skipReasons))
		}
		if est.NoEstimate != "" {
			writeln(w, sanitizeLine("Estimate: none, "+est.NoEstimate))
		} else {
			writeln(w, fmt.Sprintf("Estimate: ~%d part(s) of ≤%d input tokens, %d rule group(s): at most ~%d request(s) on a cold cache",
				est.EstParts, est.PerRequestLimit, est.RuleGroups, est.EstRequests))
		}
		if est.Triage != "" {
			writeln(w, sanitizeLine(fmt.Sprintf("Triage: %s: ~%d input tokens, ~$%.4f at $%.3f per million input tokens, apart from the provider's",
				est.Triage, est.EstTriageInputTokens, est.EstTriageCostUSD, jevInputUSDPerMTok)))
		}
	}
	if vo.DryRun {
		writeln(w, brandStyle.Render("Dry run: nothing was sent. A rerun reads only the files that changed since the cached run."))
		return
	}
	if len(vo.Diagnostics) > 0 {
		outputDiagnostics(w, &result.Result{Diagnostics: withLineInPath(diagsOf(vo.Diagnostics))}, false)
	}
	counts := map[string]int{}
	for i := range vo.Rules {
		counts[vo.Rules[i].Verdict]++
		writeln(w, verifyRuleLine(&vo.Rules[i]))
	}
	summary := fmt.Sprintf("Verified %d rule(s) against %s with %s/%s effort=%s: %d compliant, %d violated, %d not applicable, %d unknown",
		len(vo.Rules), vo.Scope, vo.Provider, vo.Model, orDefault(vo.Effort, "default"),
		counts[verifyCompliant], counts[verifyViolated], counts[verifyNotApplicable], counts[verifyUnknown])
	writeln(w, brandStyle.Render(sanitizeLine(summary)))
}

// verifyRuleLine renders one rule's outcome as a line of the human report:
// its ID, its verdict, the first location cited and the explanation.
func verifyRuleLine(vr *verifyRule) string {
	line := fmt.Sprintf("%-12s %-15s", vr.ID, vr.Verdict)
	if len(vr.Evidence) > 0 {
		ev := vr.Evidence[0]
		line += fmt.Sprintf(" %s:%d", ev.File, ev.Line)
		if !ev.LineConfirmed {
			line += " (line approximate)"
		}
	}
	if vr.Explanation != "" {
		line += "  " + vr.Explanation
	}
	if verdictWithoutReasons(vr) {
		line += "  (no explanation, confidence or evidence given)"
	}
	return sanitizeLine(line)
}

// verdictWithoutReasons reports a compliant or violated verdict that came
// with no explanation, no confidence and no evidence: an answer, not a
// judgement anyone can check. Other verdicts carry none by design.
func verdictWithoutReasons(vr *verifyRule) bool {
	return (vr.Verdict == verifyCompliant || vr.Verdict == verifyViolated) &&
		strings.TrimSpace(vr.Explanation) == "" && vr.Confidence == 0 && len(vr.Evidence) == 0
}

// verifyFail reports a fatal error in the selected format, with the files
// skipped so far: a tree whose every file was skipped fails, and the report
// must still say why.
func (r *verifyRun) verifyFail(code int, err error) error {
	var already *exitError
	if errors.As(err, &already) {
		return err
	}
	if r.opts.format == formatJSON {
		vo := verifyOutput{
			ExitCode: code, Rules: []verifyRule{}, Error: err.Error(), Skipped: r.skipped,
			Diagnostics: explainDiagnostics(r.resolutionDiags, false),
		}
		if r.diffSource.Kind != "" {
			vo.Scope = r.diffSource.String()
		}
		return r.writeVerify(&vo, err)
	}
	if len(r.resolutionDiags) > 0 {
		outputDiagnostics(r.out, &result.Result{Diagnostics: withLineInPath(r.resolutionDiags)}, false)
	}
	return withExitCode(code, err)
}

// relocateEvidence checks evidence line numbers against the files sent. The
// lines are numbered in the prompt, so the model's line should hold its
// excerpt; this confirms it, and catches a miscount. The line is confirmed
// when the reported line holds the excerpt, or corrected when the excerpt
// occurs exactly once; with several other occurrences the model's line is
// kept, unconfirmed, since picking one would be a guess. An excerpt found
// only once its HTML entities are decoded is replaced by the decoded text.
// Only files that were sent are consulted, so a path the model invents
// reads nothing.
func relocateEvidence(rules []verifyRule, files []ruleeval.File) {
	var lines map[string][]string // built on first use
	for i := range rules {
		for j := range rules[i].Evidence {
			ev := &rules[i].Evidence[j]
			needle := excerptNeedle(ev.Excerpt)
			if needle == "" || ev.File == "" {
				continue
			}
			if lines == nil {
				lines = make(map[string][]string, len(files))
				for _, f := range files {
					lines[f.Path] = contentLines(f.Content)
				}
			}
			fileLines := lines[path.Clean(ev.File)]
			line, ok := locateExcerpt(fileLines, needle, ev.Line)
			if !ok {
				// Models sometimes quote code HTML-escaped (`--&gt;` for
				// `-->`). When only the decoded excerpt is in the file, it
				// is the quote, and the record keeps it as the file has it.
				decoded := html.UnescapeString(ev.Excerpt)
				decodedNeedle := excerptNeedle(decoded)
				if decoded == ev.Excerpt || decodedNeedle == "" {
					continue
				}
				if line, ok = locateExcerpt(fileLines, decodedNeedle, ev.Line); !ok {
					continue
				}
				ev.Excerpt = decoded
			}
			if line != ev.Line {
				ev.ReportedLine = ev.Line
				ev.Line = line
			}
			ev.LineConfirmed = true
		}
	}
}

// minNeedle is the shortest excerpt fragment worth matching: anything
// shorter (a lone brace, `if err`) says nothing about where it was taken.
// Longer but common lines (`return nil`) are left to locateExcerpt, which
// refuses to pick among several matches.
const minNeedle = 8

// excerptNeedle reduces an excerpt to the text to search for: its first
// non-blank line, without the line number and tab the prompt shows it with
// should the model have copied them, cut at an ellipsis the model may use
// to shorten a quote, trimmed. Too short a fragment gives "".
func excerptNeedle(excerpt string) string {
	for _, l := range strings.Split(excerpt, "\n") {
		l = strings.TrimSpace(l)
		if num, rest, found := strings.Cut(l, "\t"); found && num != "" && strings.Trim(num, "0123456789") == "" {
			l = strings.TrimSpace(rest)
		}
		if l == "" {
			continue
		}
		for _, ell := range []string{"...", "…"} {
			if before, _, found := strings.Cut(l, ell); found {
				l = strings.TrimSpace(before)
			}
		}
		if len(l) < minNeedle {
			return ""
		}
		return collapseSpace(l)
	}
	return ""
}

// collapseSpace turns every run of whitespace in s into one space. Models
// quote code with alignment padding (gofmt's) shrunk, so excerpts and lines
// are compared collapsed.
func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// locateExcerpt returns the 1-based line holding needle (whitespace
// collapsed, as excerptNeedle returns it): want itself when it does, else
// the only line that does. ok is false when no line does, or when several
// do and want is not one of them.
func locateExcerpt(lines []string, needle string, want int) (line int, ok bool) {
	if want >= 1 && want <= len(lines) && strings.Contains(collapseSpace(lines[want-1]), needle) {
		return want, true
	}
	for i, l := range lines {
		if !strings.Contains(collapseSpace(l), needle) {
			continue
		}
		if line != 0 {
			return 0, false // ambiguous
		}
		line = i + 1
	}
	return line, line != 0
}

// verdictRecorder keeps the provider's verdict for each rule: the evaluator
// only turns violations into diagnostics, and verify needs to tell compliant
// from not applicable.
type verdictRecorder struct {
	mu       sync.Mutex
	verdicts map[string]*ruleeval.EvalResponse
	// incomplete lists rules whose batch left part of the tree unjudged
	// (BatchResponse.Errors: a hunk over the input budget, say).
	incomplete map[string]bool
	// sent and judged hold, by entity and rule, each rule sent to the
	// provider and each that came back with a verdict ruleeval knows: what
	// check needs for SPCFGFAIL-003, where a rule ID is unique within its
	// Realm only.
	sent, judged map[ruleKey]bool
	// dropPartial makes the batch wrapper drop every verdict but violated
	// from a batch that reports a partial failure (hasPartialFailure), so the
	// evaluator reports those rules as given no verdict and caches nothing
	// for them: check's reading of SPCFGFAIL-003. rule verify leaves it off
	// and reports such rules unknown itself (markIncomplete).
	dropPartial bool
}

// ruleKey names a rule input: its entity and its rule ID.
type ruleKey struct{ entity, rule string }

func newVerdictRecorder() *verdictRecorder {
	return &verdictRecorder{
		verdicts: map[string]*ruleeval.EvalResponse{}, incomplete: map[string]bool{},
		sent: map[ruleKey]bool{}, judged: map[ruleKey]bool{},
	}
}

// record notes that the rule of entity was sent to the provider, and judged
// when resp holds a verdict ruleeval knows.
func (v *verdictRecorder) record(entityID, ruleID string, resp *ruleeval.EvalResponse) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := ruleKey{entityID, ruleID}
	v.sent[k] = true
	if resp != nil && verdictRank(resp.Verdict) > 0 {
		v.judged[k] = true
	}
}

// recordDecided records resp, a verdict the evaluator decided itself without
// the provider (EventOutOfScope), as the provider's verdicts are recorded:
// the rule counts as judged, with that verdict.
func (v *verdictRecorder) recordDecided(entityID, ruleID string, resp *ruleeval.EvalResponse) {
	v.put(ruleID, resp)
	v.record(entityID, ruleID, resp)
}

// wasJudged reports whether the rule of entity was sent and judged, and
// whether it was sent at all.
func (v *verdictRecorder) wasJudged(entityID, ruleID string) (judged, sent bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := ruleKey{entityID, ruleID}
	return v.judged[k], v.sent[k]
}

// put records resp for id. The Claude provider already merges the parts of
// a split tree into one verdict per call, but a provider may report a rule
// more than once, so responses are merged rather than overwritten: violated
// outranks compliant, which outranks not_applicable (the provider's own
// precedence), and violations pool their evidence.
func (v *verdictRecorder) put(id string, resp *ruleeval.EvalResponse) {
	if resp == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	cur, ok := v.verdicts[id]
	switch {
	case !ok || verdictRank(resp.Verdict) > verdictRank(cur.Verdict):
		c := *resp
		c.Evidence = append([]ruleeval.Location(nil), resp.Evidence...)
		v.verdicts[id] = &c
	case resp.Verdict == ruleeval.Violated && cur.Verdict == ruleeval.Violated:
		cur.Evidence = append(cur.Evidence, resp.Evidence...)
		if resp.Confidence > cur.Confidence {
			cur.Confidence = resp.Confidence
		}
		if cur.Explanation == "" {
			cur.Explanation = resp.Explanation
		}
	}
}

// markIncomplete records that ids were not judged against the whole tree.
func (v *verdictRecorder) markIncomplete(ids ...string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, id := range ids {
		v.incomplete[id] = true
	}
}

func verdictRank(v ruleeval.Verdict) int {
	switch v {
	case ruleeval.Violated:
		return 3
	case ruleeval.Compliant:
		return 2
	case ruleeval.NotApplicable:
		return 1
	}
	return 0
}

func (v *verdictRecorder) report(inputs []ruleeval.RuleInput) []verifyRule {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]verifyRule, 0, len(inputs))
	for i := range inputs {
		rule := inputs[i].Rule
		vr := verifyRule{ID: rule.ID, State: rule.State, Verdict: verifyUnknown, body: rule.Body, revision: rule.Revision}
		if resp, ok := v.verdicts[rule.ID]; ok {
			switch resp.Verdict {
			case ruleeval.Compliant:
				vr.Verdict = verifyCompliant
			case ruleeval.Violated:
				vr.Verdict = verifyViolated
			case ruleeval.NotApplicable:
				vr.Verdict = verifyNotApplicable
			}
			vr.Explanation = resp.Explanation
			vr.Confidence = resp.Confidence
			for _, loc := range resp.Evidence {
				vr.Evidence = append(vr.Evidence, verifyEvidence{Location: loc})
			}
		}
		// A violation found in the parts that were judged stands; anything
		// else says nothing about the parts that were not.
		if v.incomplete[rule.ID] && vr.Verdict != verifyViolated {
			if vr.Verdict != verifyUnknown {
				vr.Explanation = strings.TrimSpace("Only part of the tree was judged (see RE002); the rest could be " +
					"in breach. Partial verdict: " + vr.Verdict + ". " + vr.Explanation)
			}
			vr.Verdict = verifyUnknown
		}
		out = append(out, vr)
	}
	return out
}

// verdictProvider forwards to a provider and records its verdicts. It
// forwards the optional Describer, Auditor, ConflictChecker and
// UsageReporter capabilities too.
type verdictProvider struct {
	inner ruleeval.Provider
	rec   *verdictRecorder
}

func (p *verdictProvider) Evaluate(ctx context.Context, req ruleeval.EvalRequest) (*ruleeval.EvalResponse, error) { //nolint:gocritic // ruleeval.Provider signature
	resp, err := p.inner.Evaluate(ctx, req)
	if err == nil {
		p.rec.put(req.Rule.ID, resp)
		p.rec.record(req.EntityID, req.Rule.ID, resp)
	} else {
		p.rec.record(req.EntityID, req.Rule.ID, nil)
	}
	return resp, err
}

func (p *verdictProvider) Model() string {
	if d, ok := p.inner.(ruleeval.Describer); ok {
		return d.Model()
	}
	return ""
}

func (p *verdictProvider) PromptVersion() string {
	if d, ok := p.inner.(ruleeval.Describer); ok {
		return d.PromptVersion()
	}
	return ""
}

// AuditPromptVersion forwards ruleeval.Auditor: "" when the wrapped
// provider cannot audit, which makes Evaluator.Audit refuse it.
func (p *verdictProvider) AuditPromptVersion() string {
	if a, ok := p.inner.(ruleeval.Auditor); ok {
		return a.AuditPromptVersion()
	}
	return ""
}

// ConflictPromptVersion and CheckConflict forward ruleeval.ConflictChecker,
// so verify checks a Draft override against the rule it overrides (RE007,
// RUL-023) as check does. "" when the wrapped provider can't, which turns
// the check off. Conflict answers are not verdicts, so nothing is recorded.
func (p *verdictProvider) ConflictPromptVersion() string {
	if c, ok := p.inner.(ruleeval.ConflictChecker); ok {
		return c.ConflictPromptVersion()
	}
	return ""
}

func (p *verdictProvider) CheckConflict(ctx context.Context, req ruleeval.ConflictRequest) (*ruleeval.ConflictResponse, error) { //nolint:gocritic // ruleeval.ConflictChecker signature
	c, ok := p.inner.(ruleeval.ConflictChecker)
	if !ok {
		return nil, errors.New("provider cannot check override conflicts")
	}
	return c.CheckConflict(ctx, req)
}

func (p *verdictProvider) Usage() ruleeval.Usage {
	if u, ok := p.inner.(ruleeval.UsageReporter); ok {
		return u.Usage()
	}
	return ruleeval.Usage{}
}

// verdictBatchProvider is verdictProvider for a BatchProvider, so the
// evaluator keeps its grouped request path.
type verdictBatchProvider struct {
	verdictProvider
	batch ruleeval.BatchProvider
}

func (p *verdictBatchProvider) EvaluateBatch(ctx context.Context, req ruleeval.BatchRequest) (*ruleeval.BatchResponse, error) { //nolint:gocritic // ruleeval.BatchProvider signature
	resp, err := p.batch.EvaluateBatch(ctx, req)
	if err == nil && resp != nil && p.rec.dropPartial && hasPartialFailure(resp.Errors) {
		dropUnviolated(resp)
	}
	for i := range req.Inputs {
		var v *ruleeval.EvalResponse
		if err == nil && resp != nil {
			v = resp.Verdicts[req.Inputs[i].Rule.ID]
		}
		p.rec.record(req.EntityID, req.Inputs[i].Rule.ID, v)
	}
	if resp != nil {
		for id, v := range resp.Verdicts {
			p.rec.put(id, v)
		}
		if hasPartialFailure(resp.Errors) {
			ids := make([]string, len(req.Inputs))
			for i := range req.Inputs {
				ids[i] = req.Inputs[i].Rule.ID
			}
			p.rec.markIncomplete(ids...)
		}
	}
	return resp, err
}

// dropUnviolated removes from resp every verdict but violated. A batch that
// reports a partial failure may have judged its rules on part of the diff
// only, and its errors don't say which rules as a field, so none of its
// verdicts that clears a rule is a result (SPCFGFAIL-003). A violation found
// in the parts judged stands.
func dropUnviolated(resp *ruleeval.BatchResponse) {
	kept := make(map[string]*ruleeval.EvalResponse, len(resp.Verdicts))
	for id, v := range resp.Verdicts {
		if v != nil && v.Verdict == ruleeval.Violated {
			kept[id] = v
		}
	}
	resp.Verdicts = kept
}

// hasPartialFailure reports whether errs, a batch's non-fatal errors, may
// have left a rule judged on part of the tree. A rule the API refused to
// ask about (claude.ErrSchemaTooLarge, even alone) gets no verdict at all,
// so it reports unknown by itself and says nothing about the other rules
// of its request.
func hasPartialFailure(errs []error) bool {
	for _, err := range errs {
		if !errors.Is(err, claude.ErrSchemaTooLarge) {
			return true
		}
	}
	return false
}

// auditStore is the evaluation cache as rule verify uses it: only what the
// provider keeps itself (ruleeval.BlobStore), never whole verdicts. A
// verdict served from the cache never reaches the provider, nor so the
// recorder that tells compliant from not applicable, whereas what an audit
// in parts keeps (each file's findings per rule, and each judgement) comes
// back through the provider's response. An audit that fits one request is
// therefore not cached.
type auditStore struct{ blobs ruleeval.BlobStore }

func (auditStore) Get(string) (*ruleeval.EvalResponse, bool, error) { return nil, false, nil }

func (auditStore) Put(string, *ruleeval.EvalResponse) error { return nil }

func (s auditStore) GetBlob(key string) (value []byte, ok bool, err error) {
	return s.blobs.GetBlob(key)
}

func (s auditStore) PutBlobs(values map[string][]byte) error { return s.blobs.PutBlobs(values) }

// wrapRecording wraps p, exposing EvaluateBatch only when p has it.
func wrapRecording(p ruleeval.Provider, rec *verdictRecorder) ruleeval.Provider {
	base := verdictProvider{inner: p, rec: rec}
	if b, ok := p.(ruleeval.BatchProvider); ok {
		return &verdictBatchProvider{verdictProvider: base, batch: b}
	}
	return &base
}
