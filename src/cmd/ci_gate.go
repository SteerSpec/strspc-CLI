package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/remote"
)

// The trusted strspc gate is SteerSpec/.github's strspc-required.yml, which an
// organization ruleset requires at refs/tags/v1. Each gated repository
// configures it with the repository variables below. Their names, defaults
// and meanings are those of strspc-required.yml at v1 and of the "Trusted
// strspc gate" section of SteerSpec/.github's README.

// gateSetupURL is the setup of the trusted gate.
const gateSetupURL = "https://github.com/SteerSpec/.github#trusted-strspc-gate"

// gateVar is one repository variable strspc-required.yml reads.
type gateVar struct {
	name string
	// def is the default, as the README shows it.
	def string
	// effective returns what the gate does with value, "" when unset, in the
	// form the default is given: two values with the same effect are equal.
	effective func(value string) string
	// valid reports whether value is one the gate accepts.
	valid func(value string) bool
}

var (
	gateTrue  = func(v string) bool { return v == "true" || v == "false" }
	gateState = regexp.MustCompile(`^(none|[DAPIRT](,[DAPIRT])*)$`)
	// gateGlobs is what STRSPC_REFS_EXCLUDE may hold: comma-separated globs,
	// as strspc refs --exclude reads them, printable, with no space, quote,
	// backslash, backquote or $, so the value can't be read as anything but
	// globs, here or in a shell command.
	gateGlobs = regexp.MustCompile("^[^\\x00-\\x20\\x7f'\"`$\\\\]+$")
)

// orDefaultTrue is the effect of a variable the gate tests with != 'false'.
func orDefaultTrue(v string) string {
	if v == "false" {
		return "false"
	}
	return "true"
}

// orDefaultFalse is the effect of a variable the gate tests with == 'true'.
func orDefaultFalse(v string) string {
	if v == "true" {
		return "true"
	}
	return "false"
}

// gateVars are the variables strspc-required.yml reads, in the README's order.
var gateVars = []gateVar{
	{
		name: "STRSPC_RULES_PATH", def: ciDefaultRulesDir,
		effective: func(v string) string { return strings.TrimSuffix(orDefault(v, ciDefaultRulesDir), "/") + "/" },
		valid:     validGatePath,
	},
	{name: "STRSPC_CORE", def: "false", effective: orDefaultFalse, valid: gateTrue},
	{name: "STRSPC_REFS", def: "false", effective: orDefaultFalse, valid: gateTrue},
	{
		name: "STRSPC_REFS_ALLOW_STATE", def: "D",
		effective: func(v string) string { return orDefault(v, "D") },
		valid:     gateState.MatchString,
	},
	{
		name: "STRSPC_REFS_EXCLUDE", def: "",
		effective: func(v string) string { return v },
		valid:     func(v string) bool { return len(v) <= 1024 && gateGlobs.MatchString(v) },
	},
	{
		name: "STRSPC_CLI_VERSION", def: "latest",
		effective: func(v string) string { return orDefault(v, "latest") },
		valid:     ciCLIVersion.MatchString,
	},
	{name: "STRSPC_LINT", def: "true", effective: orDefaultTrue, valid: gateTrue},
	{name: "STRSPC_CHECK", def: "true", effective: orDefaultTrue, valid: gateTrue},
	{name: "STRSPC_REQUIRE_EVALUATOR", def: "true", effective: orDefaultTrue, valid: gateTrue},
	{
		name: "STRSPC_RELEASE_BRANCH", def: "",
		effective: func(v string) string { return v },
		valid:     validBranchName,
	},
}

// validGatePath reports whether v is a realm directory the gate may be given:
// relative, inside the repository, with no .. element.
func validGatePath(v string) bool {
	if !ciSafeValue.MatchString(v) || strings.HasPrefix(v, "/") {
		return false
	}
	clean := strings.TrimSuffix(v, "/")
	if slices.Contains(strings.Split(clean, "/"), "..") {
		return false
	}
	return filepath.IsLocal(filepath.FromSlash(clean))
}

func gateVarNamed(name string) gateVar {
	for _, v := range gateVars {
		if v.name == name {
			return v
		}
	}
	panic("unknown gate variable " + name) // a bug: the names are fixed
}

// gateWant is what the repository needs of one variable.
type gateWant struct {
	name string
	// used is false for a variable the gate doesn't read for this repository,
	// such as STRSPC_REFS_EXCLUDE without STRSPC_REFS.
	used bool
	// free is true for a variable the repository says nothing about, such
	// as STRSPC_CLI_VERSION when no caller pins a release. The variables are
	// the admins' and the files a pull request's, so a silent file never
	// overrides what an admin set: a free variable is kept as it is.
	free bool
	// value is the effect wanted, in the form gateVar.effective returns.
	value string
	// set is the value to set, "" when the default gives value.
	set string
	// why says where value comes from.
	why string
}

// gatePlan is what strspc ci gate derives from a repository.
type gatePlan struct {
	kind      string
	rulesPath string
	wants     []gateWant
	// notes are things the user should know that no variable fixes.
	notes []string
	// ungated is true when the plan turns every job of the gate off: the
	// repository has neither a realm nor a config. --apply refuses it.
	ungated bool
	// problems are what the repository's files do wrong under the gate,
	// whatever its variables: --check fails on them, --apply sets the
	// variables and then fails, and the default mode prints them.
	problems []string
	// releaseBranch is the STRSPC_RELEASE_BRANCH opted into with
	// --release-branch, "" for none.
	releaseBranch string
}

// validBranchName reports whether b is a branch name strspc ci gate may set:
// a safe value (ciSafeValue) that git accepts as a branch.
func validBranchName(b string) bool {
	if !ciSafeValue.MatchString(b) || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.HasSuffix(b, ".lock") || strings.HasSuffix(b, ".") || strings.Contains(b, "..") ||
		strings.Contains(b, "//") || strings.Contains(b, "@{") || strings.Contains(b, ":") || strings.Contains(b, "~") {
		return false
	}
	for _, part := range strings.Split(b, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func (p *gatePlan) want(name string) *gateWant {
	for i := range p.wants {
		if p.wants[i].name == name {
			return &p.wants[i]
		}
	}
	return nil
}

// gateCaller is a job that calls strspc-lint.yml or strspc-check.yml of
// SteerSpec/.github, hand-written or not, with its inputs as written.
type gateCaller struct {
	path     string
	reusable string
	with     map[string]string
	secrets  []string
}

// gateCallers returns the jobs under dir/.github/workflows that call
// strspc-lint.yml or strspc-check.yml, in file and job order.
func gateCallers(dir string) []gateCaller {
	var out []gateCaller
	for _, f := range readWorkflowFiles(dir) {
		var wf struct {
			Jobs map[string]struct {
				Uses    string         `yaml:"uses"`
				With    map[string]any `yaml:"with"`
				Secrets any            `yaml:"secrets"`
			} `yaml:"jobs"`
		}
		if yaml.Unmarshal(f.data, &wf) != nil {
			continue
		}
		for _, id := range sortedKeys(wf.Jobs) {
			job := wf.Jobs[id]
			m := reusableUses.FindStringSubmatch(job.Uses)
			if m == nil {
				continue
			}
			name := reusableFileName(m[1])
			if name != reusableLint && name != reusableCheck {
				continue
			}
			with := map[string]string{}
			for k, v := range job.With {
				with[k] = scalarString(v)
			}
			out = append(out, gateCaller{path: f.path, reusable: name, with: with, secrets: callerSecrets(job.Secrets)})
		}
	}
	return out
}

// isExpression reports whether an input holds a GitHub expression, whose
// value is known only in a run.
func isExpression(v string) bool { return strings.Contains(v, "${{") }

// callerInput returns the first value, not an expression, that a caller of
// one of reusables gives input, and the file it is in.
func callerInput(callers []gateCaller, input string, reusables ...string) (value, path string, ok bool) {
	for _, c := range callers {
		if !slices.Contains(reusables, c.reusable) {
			continue
		}
		if v, has := c.with[input]; has && !isExpression(v) {
			return v, c.path, true
		}
	}
	return "", "", false
}

// callerConflicts returns an error when two callers of one of reusables give
// input different values, neither an expression: the gate runs once, so it
// can't match both, and picking one would depend on file and job order.
func callerConflicts(callers []gateCaller, input string, reusables ...string) error {
	var first, firstPath string
	for _, c := range callers {
		if !slices.Contains(reusables, c.reusable) {
			continue
		}
		v, has := c.with[input]
		if !has || isExpression(v) {
			continue
		}
		v = strings.ReplaceAll(strings.TrimSpace(v), " ", "")
		switch {
		case firstPath == "":
			first, firstPath = v, c.path
		case v != first:
			return fmt.Errorf("the callers pass different %s inputs (%s in %s, %s in %s): make them agree, then rerun",
				input, printableText(first), printableText(firstPath), printableText(v), printableText(c.path))
		}
	}
	return nil
}

// realmID returns the id of the realm.json under rulesPath in dir, "" when
// there is none. A manifest that can't be read or doesn't match its schema
// is an error: STRSPC_CORE isn't guessed.
func realmID(ctx context.Context, dir, rulesPath string) (string, error) {
	if !hasRealmManifest(dir, rulesPath) {
		return "", nil
	}
	path := filepath.Join(dir, filepath.FromSlash(rulesPath), "realm.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", printableText(path), err)
	}
	// SEC-006: the manifest is checked against its schema before its ID is
	// used to choose STRSPC_CORE.
	if err := newSchemaValidator(ctx).validateRealmManifest(path, data); err != nil {
		return "", fmt.Errorf("validating the realm manifest: %w", err)
	}
	rf, err := entity.ParseRealm(data)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", printableText(path), err)
	}
	return rf.Realm.ID, nil
}

// deriveGate derives the variables the repository at dir needs from its
// callers and files. branchExists reports whether the repository has a
// branch. releaseBranch is the STRSPC_RELEASE_BRANCH the user opted into
// (--release-branch), "" for none.
func deriveGate(ctx context.Context, dir string, branchExists func(string) (bool, error), releaseBranch string) (*gatePlan, error) {
	callers := gateCallers(dir)
	for _, in := range []struct {
		name      string
		reusables []string
	}{
		{"path", []string{reusableLint}},
		{"core", []string{reusableLint}},
		{"refs", []string{reusableLint, reusableCheck}},
		{"refs-allow-state", []string{reusableLint, reusableCheck}},
		{"refs-exclude", []string{reusableLint, reusableCheck}},
		{"require-evaluator", []string{reusableCheck}},
	} {
		if err := callerConflicts(callers, in.name, in.reusables...); err != nil {
			return nil, fmt.Errorf("reading the callers: %w", err)
		}
	}
	plan := &gatePlan{rulesPath: ciDefaultRulesDir}
	if v, _, ok := callerInput(callers, "path", reusableLint); ok && hasRealmManifest(dir, v) {
		plan.rulesPath = v
	}
	plan.kind = detectCIKind(dir, plan.rulesPath)
	realm := plan.kind == ciKindRealm
	fi, err := os.Stat(filepath.Join(dir, ".strspc", "config.yaml"))
	hasConfig := err == nil && fi.Mode().IsRegular()

	add := func(name string, used bool, value, why string) {
		v := gateVarNamed(name)
		w := gateWant{name: name, used: used, value: v.effective(value), why: why}
		if used && w.value != v.effective("") {
			w.set = value
		}
		plan.wants = append(plan.wants, w)
	}
	keep := func(name string, used bool, why string) {
		plan.wants = append(plan.wants, gateWant{name: name, used: used, free: true, why: why})
	}

	add("STRSPC_RULES_PATH", realm, plan.rulesPath, "the realm directory")
	core, why := "false", "not the core realm"
	id, err := realmID(ctx, dir, plan.rulesPath)
	if err != nil {
		return nil, fmt.Errorf("deciding STRSPC_CORE: %w", err)
	}
	if id == coreRealmID {
		core, why = "true", "realm.json is the core realm"
	} else if v, p, ok := callerInput(callers, "core", reusableLint); ok && v == "true" {
		core, why = "true", p+" passes core: true"
	}
	add("STRSPC_CORE", realm, core, why)

	refs := ""
	if v, p, ok := callerInput(callers, "refs", reusableLint, reusableCheck); ok {
		refs = orDefaultFalse(v)
		add("STRSPC_REFS", true, refs, p+" passes refs: "+refs)
	} else {
		const why = "no caller passes refs: kept as set"
		keep("STRSPC_REFS", true, why)
		keep("STRSPC_REFS_ALLOW_STATE", true, why)
		keep("STRSPC_REFS_EXCLUDE", true, why)
	}
	if refs != "" {
		// The caller that passes refs sets how citations are checked, its
		// defaults included.
		allow, allowWhy := "", "the callers' default"
		if v, p, ok := callerInput(callers, "refs-allow-state", reusableLint, reusableCheck); ok {
			// An empty refs-allow-state input allows no state; the gate
			// spells that none.
			allow, allowWhy = orDefault(strings.ReplaceAll(v, " ", ""), "none"), p+" passes refs-allow-state"
		}
		add("STRSPC_REFS_ALLOW_STATE", refs == "true", allow, allowWhy)
		exclude, excludeWhy := "", "no caller passes refs-exclude"
		if v, p, ok := callerInput(callers, "refs-exclude", reusableLint, reusableCheck); ok && v != "" {
			exclude, excludeWhy = v, p+" passes refs-exclude"
		}
		add("STRSPC_REFS_EXCLUDE", refs == "true", exclude, excludeWhy)
	}

	cli, cliWhy, err := callerCLIVersion(callers)
	if err != nil {
		return nil, fmt.Errorf("deciding STRSPC_CLI_VERSION: %w", err)
	}
	if cli == "" {
		keep("STRSPC_CLI_VERSION", true, cliWhy+": kept as set")
	} else {
		add("STRSPC_CLI_VERSION", true, cli, cliWhy)
	}

	if realm {
		add("STRSPC_LINT", true, "true", "a realm repository: the gate lints and diffs "+plan.rulesPath)
	} else {
		add("STRSPC_LINT", true, "false", "no realm.json under "+plan.rulesPath+": the lint job would fail")
	}
	if hasConfig {
		add("STRSPC_CHECK", true, "true", ".strspc/config.yaml names the rules to check")
	} else {
		add("STRSPC_CHECK", true, "false", "no .strspc/config.yaml: the check job would fail")
	}
	if hasConfig {
		if p := keyedCheckCaller(callers); p != "" {
			plan.problems = append(plan.problems, printableText(p)+" passes an API key to strspc-check.yml while the gate's check job runs: "+
				"where it runs on pull_request, the gate evaluates the same pull request, so each change is evaluated, and billed, twice. "+
				"Leave the key to the gate: strspc ci init --kind consumer --gated --force for a workflow ci init wrote, or drop the key secret by hand.")
		}
	}
	if v, p, ok := callerInput(callers, "require-evaluator", reusableCheck); ok {
		v = orDefaultTrue(v)
		add("STRSPC_REQUIRE_EVALUATOR", hasConfig, v, p+" passes require-evaluator: "+v)
	} else {
		keep("STRSPC_REQUIRE_EVALUATOR", hasConfig, "no caller passes require-evaluator: kept as set")
	}

	// STRSPC_RELEASE_BRANCH skips the lifecycle diff on pull requests from
	// the branch into main. It is safe only where the branch changes through
	// pull requests alone, which the repository's files can't show, so it is
	// never derived: it is set only on --release-branch, which --apply checks
	// against the branch's rules. Without it, it is kept as set, and a
	// develop that promotes into main is only suggested.
	suggest := ""
	hasDevelop, err := branchExists("develop")
	if err != nil {
		return nil, fmt.Errorf("looking for develop: %w", err)
	}
	if hasDevelop {
		hasMain, err := branchExists("main")
		if err != nil {
			return nil, fmt.Errorf("looking for main: %w", err)
		}
		if hasMain {
			suggest = "develop"
		}
	}
	switch {
	case releaseBranch != "":
		add("STRSPC_RELEASE_BRANCH", true, releaseBranch, "--release-branch")
		plan.releaseBranch = releaseBranch
		plan.notes = append(plan.notes, "--apply sets STRSPC_RELEASE_BRANCH only once the GitHub API shows a pull_request rule on "+
			printableText(releaseBranch)+"; set it by hand only after checking that")
	case suggest != "":
		keep("STRSPC_RELEASE_BRANCH", true, "kept as set; develop promotes into main: --release-branch develop sets it")
		plan.notes = append(plan.notes, "STRSPC_RELEASE_BRANCH skips the lifecycle diff on pull requests from that branch into main. "+
			"Pass --release-branch develop only if branch rules require a pull request to change develop; --apply checks that it does")
	default:
		keep("STRSPC_RELEASE_BRANCH", true, "kept as set; no develop branch that promotes into main")
	}

	for _, w := range plan.wants {
		if w.set != "" && !gateVarNamed(w.name).valid(w.set) {
			return nil, fmt.Errorf("%s would be %q (%s), which strspc-required.yml doesn't accept", w.name, printableText(w.set), printableText(w.why))
		}
	}
	if !realm && !hasConfig && refs != "true" {
		plan.ungated = true
		plan.notes = append(plan.notes, "the repository has neither a realm under "+plan.rulesPath+
			" nor .strspc/config.yaml: with STRSPC_LINT and STRSPC_CHECK false the gate would check nothing. Run strspc ci init first.")
	}
	return plan, nil
}

// callerSecrets returns the secrets a job passes to a reusable workflow: the
// names of a secrets: mapping, or "inherit" for secrets: inherit, which
// passes every secret the caller sees, the evaluator key included.
func callerSecrets(v any) []string {
	switch s := v.(type) {
	case map[string]any:
		return sortedKeys(s)
	case string:
		if s == "inherit" {
			return []string{"inherit"}
		}
	}
	return nil
}

// keyedCheckCaller returns the file of the first strspc-check.yml caller that
// passes a secret other than STRSPC_GITHUB_TOKEN, an evaluator API key, or
// inherits them all; "" when none does.
func keyedCheckCaller(callers []gateCaller) string {
	for _, c := range callers {
		if c.reusable == reusableCheck && slices.ContainsFunc(c.secrets, func(s string) bool { return s != "STRSPC_GITHUB_TOKEN" }) {
			return c.path
		}
	}
	return ""
}

// callerCLIVersion returns the strspc release the callers pin, and where it
// comes from. Callers that pin different releases are an error: the gate
// runs one.
func callerCLIVersion(callers []gateCaller) (version, why string, err error) {
	pins := map[string][]string{}
	for _, c := range callers {
		v, ok := c.with["cli-version"]
		if !ok || isExpression(v) {
			continue
		}
		pins[v] = append(pins[v], c.path)
	}
	switch len(pins) {
	case 0:
		return "", "no caller pins cli-version", nil
	case 1:
		for v, paths := range pins {
			return v, strings.Join(slices.Compact(paths), ", ") + " pins cli-version " + v, nil
		}
	}
	var desc []string
	for _, v := range sortedKeys(pins) {
		desc = append(desc, fmt.Sprintf("%s in %s", printableText(v), strings.Join(slices.Compact(pins[v]), ", ")))
	}
	return "", "", fmt.Errorf("the callers pin different strspc releases (%s): pin one, with strspc ci update --cli-version, then rerun", strings.Join(desc, "; "))
}

// localBranchExists reports whether the clone at dir knows the branch as a
// branch of origin. A local branch alone doesn't count: the gate reads the
// repository's.
func localBranchExists(dir string) func(string) (bool, error) {
	return func(branch string) (bool, error) {
		err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch).Run()
		return err == nil, nil
	}
}

// githubRepoPattern matches owner/name.
var githubRepoPattern = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9-]{0,38}))/([A-Za-z0-9._-]{1,100})$`)

// githubRemote matches the URL of a GitHub remote, ssh or https.
var githubRemote = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([^/]+/[^/]+?)(?:\.git)?/?$`)

// detectGitHubRepo returns owner/name of the origin remote of the clone at dir.
func detectGitHubRepo(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return "", fmt.Errorf("no origin remote to read the repository from (%w): pass --repo owner/name", err)
	}
	m := githubRemote.FindStringSubmatch(strings.TrimSpace(string(out)))
	if len(m) < 2 || !githubRepoPattern.MatchString(m[1]) || strings.HasSuffix(m[1], "/.") || strings.HasSuffix(m[1], "/..") {
		return "", fmt.Errorf("origin isn't a GitHub repository: pass --repo owner/name")
	}
	return m[1], nil
}

// gateAPI reads and writes the variables of one repository.
type gateAPI struct {
	ctx         context.Context
	client      *http.Client
	owner, repo string
	token       string
}

// newGateClient is the client strspc ci gate goes online with. Package-level
// so tests can replace it.
var newGateClient = func() *http.Client { return newHTTPSOnlyClient(30 * time.Second) }

func (a *gateAPI) path(format string, args ...any) string {
	esc := []any{url.PathEscape(a.owner), url.PathEscape(a.repo)}
	for _, x := range args {
		esc = append(esc, url.PathEscape(fmt.Sprint(x)))
	}
	return fmt.Sprintf("/repos/%s/%s"+format, esc...)
}

func (a *gateAPI) do(method, path string, body any) (*http.Response, error) {
	var r io.Reader = http.NoBody
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encoding the request: %w", err)
		}
		r = bytes.NewReader(data)
	}
	return githubAPIRequest(a.ctx, a.client, method, path, "application/vnd.github+json", a.token, r)
}

// apiError describes a response that isn't the status wanted.
func (a *gateAPI) apiError(what string, resp *http.Response) error {
	msg, _ := githubProblem(resp, a.owner)
	hint := ""
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		hint = fmt.Sprintf(": the token in %s must be able to manage the Actions variables of %s/%s", tokenEnvVars, a.owner, a.repo)
		if a.token == "" {
			hint = fmt.Sprintf(": set %s, and add %s to %s unless it is SteerSpec", tokenEnvVars, a.owner, remote.TokenOwnersEnv)
		}
	}
	return fmt.Errorf("%s: %s%s", what, msg, hint)
}

// variables returns the repository's variables.
func (a *gateAPI) variables() (map[string]string, error) {
	out := map[string]string{}
	for page := 1; ; page++ {
		resp, err := a.do(http.MethodGet, a.path("/actions/variables?per_page=30&page=%s", page), nil)
		if err != nil {
			return nil, fmt.Errorf("reading the variables of %s/%s: %w", a.owner, a.repo, err)
		}
		var body struct {
			TotalCount int `json:"total_count"`
			Variables  []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"variables"`
		}
		if resp.StatusCode != http.StatusOK {
			err := a.apiError("reading the variables of "+a.owner+"/"+a.repo, resp)
			_ = resp.Body.Close()
			return nil, err
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("decoding the variables of %s/%s: %w", a.owner, a.repo, err)
		}
		for _, v := range body.Variables {
			out[strings.ToUpper(v.Name)] = v.Value
		}
		if len(body.Variables) == 0 || page*30 >= body.TotalCount {
			return out, nil
		}
	}
}

// branchExists reports whether the repository has branch.
func (a *gateAPI) branchExists(branch string) (bool, error) {
	resp, err := a.do(http.MethodGet, a.path("/branches/%s", branch), nil)
	if err != nil {
		return false, fmt.Errorf("looking up branch %s of %s/%s: %w", branch, a.owner, a.repo, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, a.apiError("looking up branch "+branch+" of "+a.owner+"/"+a.repo, resp)
}

// branchRequiresPR reports whether the rules that apply to branch, those of
// the repository's and its organization's rulesets, include a pull_request
// rule: the branch then changes only through pull requests.
func (a *gateAPI) branchRequiresPR(branch string) (bool, error) {
	resp, err := a.do(http.MethodGet, a.path("/rules/branches/%s", branch), nil)
	if err != nil {
		return false, fmt.Errorf("reading the rules of branch %s: %w", printableText(branch), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, a.apiError("reading the rules of branch "+printableText(branch), resp)
	}
	var rules []struct {
		Type string `json:"type"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rules); err != nil {
		return false, fmt.Errorf("decoding the rules of branch %s: %w", printableText(branch), err)
	}
	return slices.ContainsFunc(rules, func(r struct {
		Type string `json:"type"`
	},
	) bool {
		return r.Type == "pull_request"
	}), nil
}

// setVariable creates or updates a variable.
func (a *gateAPI) setVariable(name, value string, exists bool) error {
	method, path, want := http.MethodPost, a.path("/actions/variables"), http.StatusCreated
	if exists {
		method, path, want = http.MethodPatch, a.path("/actions/variables/%s", name), http.StatusNoContent
	}
	resp, err := a.do(method, path, map[string]string{"name": name, "value": value})
	if err != nil {
		return fmt.Errorf("setting %s: %w", name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != want {
		return a.apiError("setting "+name, resp)
	}
	return nil
}

// deleteVariable deletes a variable, so its default applies.
func (a *gateAPI) deleteVariable(name string) error {
	resp, err := a.do(http.MethodDelete, a.path("/actions/variables/%s", name), nil)
	if err != nil {
		return fmt.Errorf("deleting %s: %w", name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return a.apiError("deleting "+name, resp)
	}
	return nil
}

// shellWord quotes v for a POSIX shell when it holds anything but safe
// characters. The values are validated first, so none holds a quote.
func shellWord(v string) string {
	if ciSafeValue.MatchString(v) {
		return v
	}
	return "'" + v + "'"
}

// shown is a variable value for the terminal.
func shown(v string) string {
	if v == "" {
		return "(none)"
	}
	return printableText(v)
}

func newCIGateCmd() *cobra.Command {
	var (
		apply, check  bool
		repo          string
		releaseBranch string
	)
	cmd := &cobra.Command{
		Use:   "gate [path]",
		Short: "Print, check or set the variables of the trusted strspc gate",
		Long: `Derive the repository variables of the trusted strspc gate, SteerSpec/.github's
strspc-required.yml, from the repository: its kind (a realm under the rules
path, .strspc/config.yaml), the inputs its strspc-lint and strspc-check callers
pass (path, core, refs, refs-allow-state, refs-exclude, require-evaluator,
cli-version).

By default it prints them, with the gh variable set commands that set them; it
never writes. --check reads the repository's variables and exits 1 when one
doesn't match, or contradicts the repository (STRSPC_LINT=false in a realm
repository, STRSPC_RELEASE_BRANCH naming a branch that doesn't exist, a
strspc-check.yml caller passing an API key while the gate's check job runs,
so each change is billed twice); it writes nothing. The default mode prints
that last one too, and --apply sets the variables, then exits 1 on it. --apply sets the variables that differ through the GitHub API,
and deletes one whose default is wanted, printing each change; a variable that
already matches is left alone. --check and --apply need GITHUB_TOKEN or
GH_TOKEN with access to the repository's Actions variables, and an owner other
than SteerSpec listed in STRSPC_TOKEN_OWNERS.

A variable no caller decides, such as STRSPC_CLI_VERSION when no caller pins a
release, is kept as an admin set it: --check doesn't compare it and --apply
doesn't touch it. --apply refuses to turn every job of the gate off.

STRSPC_RELEASE_BRANCH skips the lifecycle diff on pull requests from that
branch into main, so it is never derived: when develop promotes into main the
command only suggests it. --release-branch <name> opts in; --apply then sets
it only after the GitHub API shows a pull_request rule on that branch, and
refuses otherwise. --apply never deletes it. --check also exits 1 when it is
set to a branch that doesn't exist or that no pull_request rule covers.

The values come from the files of the checkout, which a pull request can
change: run --apply on the default branch, not on a pull request's head.

The repository is origin's, or --repo owner/name. The organization ruleset
that requires strspc-required.yml is set up by an organization admin; this
command doesn't create it. Setup: ` + gateSetupURL + `

Examples:
  strspc ci gate
  strspc ci gate --check
  strspc ci gate --apply --repo acme/specs
  strspc ci gate --apply --release-branch develop`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			if apply && check {
				return fmt.Errorf("--apply and --check exclude each other: --check writes nothing")
			}
			if cmd.Flags().Changed("release-branch") && !validBranchName(releaseBranch) {
				return withExitCode(exitConfig, fmt.Errorf("invalid --release-branch %q: must be a branch name", printableText(releaseBranch)))
			}
			if repo == "" {
				var err error
				if repo, err = detectGitHubRepo(dir); err != nil {
					return withExitCode(exitConfig, err)
				}
			} else if !githubRepoPattern.MatchString(repo) {
				return withExitCode(exitConfig, fmt.Errorf("invalid --repo %q: must be owner/name", printableText(repo)))
			}
			owner, name, _ := strings.Cut(repo, "/")
			w := cmd.OutOrStdout()
			if !apply && !check {
				plan, err := deriveGate(cmd.Context(), dir, localBranchExists(dir), releaseBranch)
				if err != nil {
					return withExitCode(exitConfig, err)
				}
				printGatePlan(w, repo, plan)
				return nil
			}
			api := &gateAPI{ctx: cmd.Context(), client: newGateClient(), owner: owner, repo: name, token: remote.TokenForOwner(owner)}
			plan, err := deriveGate(cmd.Context(), dir, api.branchExists, releaseBranch)
			if err != nil {
				return withExitCode(exitConfig, err)
			}
			have, err := api.variables()
			if err != nil {
				return withExitCode(exitConfig, err)
			}
			if check {
				return checkGate(w, api, repo, plan, have)
			}
			return applyGate(w, api, repo, plan, have)
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "set the variables that differ, through the GitHub API")
	cmd.Flags().BoolVar(&check, "check", false, "compare the repository's variables, writing nothing; exit 1 on a mismatch")
	cmd.Flags().StringVar(&repo, "repo", "", "the repository, owner/name (default: origin's)")
	cmd.Flags().StringVar(&releaseBranch, "release-branch", "", "set STRSPC_RELEASE_BRANCH to this branch; --apply first checks that a pull_request rule covers it")
	return cmd
}

// printGatePlan prints the variables plan wants, and the commands that set
// them.
func printGatePlan(w io.Writer, repo string, plan *gatePlan) {
	writeln(w, brandStyle.Render(fmt.Sprintf("Trusted strspc gate (strspc-required.yml) for %s, a %s repository", printableText(repo), plan.kind)))
	var cmds, unused []string
	for _, want := range plan.wants {
		if !want.used {
			unused = append(unused, want.name)
			continue
		}
		if want.free {
			writeln(w, fmt.Sprintf("  %-25s %-10s %-8s %s", want.name, "-", "keep", descStyle.Render(printableText(want.why))))
			continue
		}
		how := "default"
		if want.set != "" && !plan.ungated {
			how = "set"
			cmds = append(cmds, fmt.Sprintf("gh variable set %s --repo %s --body %s", want.name, printableText(repo), shellWord(printableText(want.set))))
		}
		writeln(w, fmt.Sprintf("  %-25s %-10s %-8s %s", want.name, shown(want.value), how, descStyle.Render(printableText(want.why))))
	}
	if len(unused) > 0 {
		writeln(w, descStyle.Render("  not read for this repository: "+strings.Join(unused, ", ")))
	}
	writeln(w)
	switch {
	case plan.ungated:
		writeln(w, "Nothing to set: the gate would check nothing.")
	case len(cmds) == 0:
		writeln(w, "Every variable this repository decides keeps its default: leave them unset.")
	default:
		writeln(w, "Set them with (leave a default one unset, and a kept one as it is):")
		for _, c := range cmds {
			writeln(w, "  "+c)
		}
	}
	for _, n := range plan.notes {
		writeln(w)
		writeln(w, descStyle.Render("Note: "+n))
	}
	for _, p := range plan.problems {
		writeln(w)
		writeln(w, "contradiction: "+p)
	}
	writeln(w)
	writeln(w, descStyle.Render("strspc ci gate --apply sets them, --check compares them. The organization ruleset that requires strspc-required.yml is an org admin's step: "+gateSetupURL))
}

// gateMismatches compares have, the repository's variables, with plan.
func gateMismatches(plan *gatePlan, have map[string]string) []string {
	var out []string
	for _, want := range plan.wants {
		if !want.used || want.free {
			continue
		}
		cur, isSet := have[want.name]
		if got := gateVarNamed(want.name).effective(cur); got != want.value {
			from := "unset"
			if isSet {
				from = printableText(cur)
			}
			out = append(out, fmt.Sprintf("%s is %s (%s), want %s: %s", want.name, from, shown(got), shown(want.value), printableText(want.why)))
		}
	}
	return out
}

// gateContradictions returns what have, the repository's variables, says that
// the repository contradicts, whatever plan wants.
func gateContradictions(api *gateAPI, plan *gatePlan, have map[string]string) ([]string, error) {
	var out []string
	eff := func(name string) string { return gateVarNamed(name).effective(have[name]) }
	if plan.kind == ciKindRealm && eff("STRSPC_LINT") == "false" {
		out = append(out, "STRSPC_LINT=false in a realm repository: nothing lints or diffs "+printableText(plan.rulesPath)+", and the check job reads the realm from the base")
	}
	if b := have["STRSPC_RELEASE_BRANCH"]; b != "" {
		ok, err := api.branchExists(b)
		if err != nil {
			return nil, fmt.Errorf("checking STRSPC_RELEASE_BRANCH: %w", err)
		}
		if !ok {
			out = append(out, fmt.Sprintf("STRSPC_RELEASE_BRANCH names %s, which isn't a branch of the repository: a writer could create it and skip the lifecycle diff", printableText(b)))
		} else {
			covered, err := api.branchRequiresPR(b)
			if err != nil {
				return nil, fmt.Errorf("checking STRSPC_RELEASE_BRANCH: %w", err)
			}
			if !covered {
				out = append(out, fmt.Sprintf("STRSPC_RELEASE_BRANCH names %s, which no pull_request rule covers: a writer could push to it and skip the lifecycle diff", printableText(b)))
			}
		}
	}
	if eff("STRSPC_LINT") == "false" && eff("STRSPC_CHECK") == "false" && eff("STRSPC_REFS") == "false" {
		out = append(out, "STRSPC_LINT and STRSPC_CHECK are false and STRSPC_REFS isn't true: the gate checks nothing")
	}
	return append(out, plan.problems...), nil
}

func checkGate(w io.Writer, api *gateAPI, repo string, plan *gatePlan, have map[string]string) error {
	mismatches := gateMismatches(plan, have)
	contradictions, err := gateContradictions(api, plan, have)
	if err != nil {
		return withExitCode(exitConfig, err)
	}
	for _, m := range mismatches {
		writeln(w, "mismatch: "+m)
	}
	for _, c := range contradictions {
		writeln(w, "contradiction: "+c)
	}
	if len(mismatches)+len(contradictions) == 0 {
		writeln(w, fmt.Sprintf("The trusted gate's variables of %s match the repository.", printableText(repo)))
		return nil
	}
	return fmt.Errorf("%d mismatch(es) and %d contradiction(s) in the trusted gate's variables of %s; strspc ci gate --apply sets them",
		len(mismatches), len(contradictions), printableText(repo))
}

// checkReleaseBranch returns why branch can't be the release branch, nil
// when it can: it must exist and a pull_request rule must cover it, so it
// changes only through pull requests that were themselves diffed.
func checkReleaseBranch(api *gateAPI, branch string) error {
	ok, err := api.branchExists(branch)
	if err != nil {
		return fmt.Errorf("checking the release branch: %w", err)
	}
	if !ok {
		return fmt.Errorf("%s isn't a branch of %s/%s", printableText(branch), api.owner, api.repo)
	}
	covered, err := api.branchRequiresPR(branch)
	if err != nil {
		return fmt.Errorf("checking the release branch: %w", err)
	}
	if !covered {
		return fmt.Errorf("no pull_request rule covers %s, so a writer could push to it and skip the lifecycle diff: add it to a ruleset that requires pull requests first", printableText(branch))
	}
	return nil
}

func applyGate(w io.Writer, api *gateAPI, repo string, plan *gatePlan, have map[string]string) error {
	if plan.ungated {
		return withExitCode(exitConfig, fmt.Errorf("refusing to set the variables of %s: %s", printableText(repo), plan.notes[len(plan.notes)-1]))
	}
	if b := plan.releaseBranch; b != "" {
		if err := checkReleaseBranch(api, b); err != nil {
			return withExitCode(exitConfig, fmt.Errorf("refusing to set STRSPC_RELEASE_BRANCH=%s: %w", printableText(b), err))
		}
	}
	changed := 0
	for _, want := range plan.wants {
		if !want.used || want.free {
			continue
		}
		cur, isSet := have[want.name]
		if gateVarNamed(want.name).effective(cur) == want.value {
			continue
		}
		from := "(unset)"
		if isSet {
			from = printableText(cur)
		}
		if want.set == "" {
			if err := api.deleteVariable(want.name); err != nil {
				return withExitCode(exitConfig, err)
			}
			writeln(w, fmt.Sprintf("%s: %s → (unset)", want.name, from))
		} else {
			if err := api.setVariable(want.name, want.set, isSet); err != nil {
				return withExitCode(exitConfig, err)
			}
			writeln(w, fmt.Sprintf("%s: %s → %s", want.name, from, printableText(want.set)))
		}
		changed++
	}
	if changed == 0 {
		writeln(w, fmt.Sprintf("The trusted gate's variables of %s already match: nothing to change.", printableText(repo)))
	} else {
		writeln(w, descStyle.Render(fmt.Sprintf("%d variable(s) of %s changed.", changed, printableText(repo))))
	}
	for _, n := range plan.notes {
		writeln(w, descStyle.Render("Note: "+n))
	}
	// The variables are right to set; what the files do wrong still fails
	// the run, once they are set.
	for _, p := range plan.problems {
		writeln(w, "contradiction: "+p)
	}
	if len(plan.problems) > 0 {
		return withExitCode(exitViolations, fmt.Errorf("%d contradiction(s) in the files of %s: the variables are set, fix the files", len(plan.problems), printableText(repo)))
	}
	return nil
}
