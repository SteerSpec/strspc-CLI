package cmd

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/ruleeval/jev"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func newCIUpdateCmd() *cobra.Command {
	var (
		cliVersion  string
		rulesPath   string
		workflowRef string
		dryRun      bool
		check       bool
	)
	cmd := &cobra.Command{
		Use:   "update [path]",
		Short: "Bring the workflows strspc ci init wrote up to date",
		Long: `Rewrite the workflows strspc ci init wrote from the current templates,
keeping the inputs each one holds: the workflow ref, the cli-version pin, the
realm path and the branch. This picks up template changes, such as the pull
request notice. Only .github/workflows/strspc-lint.yml, strspc-check.yml and
strspc-deps-bump.yml are read; ci update never touches .strspc/config.yaml or
any other workflow.

--cli-version, --rules-path and --workflow-ref replace the input they name.
The secrets a workflow passes are kept as they are: ci update never adds one.
A file the current template would pass more secrets to is left alone, and
strspc ci init --force writes it.

A file is rewritten only when everything in it is what an earlier ci init
wrote for those inputs. A file that isn't, such as one edited by hand, is
never overwritten: ci update prints how it differs from what ci init would
write, and leaves it to strspc ci init --force.

--dry-run prints the changes and writes nothing. --check writes nothing and
exits 1 when a workflow is out of date, so it can run in CI. Exits 0 when the
workflows are current or updated, 1 when one is out of date with --check or
can't be updated, and 2 when the flags are invalid.

Examples:
  strspc ci update
  strspc ci update --dry-run
  strspc ci update --cli-version 1.48.0
  strspc ci update --check`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cliVersion != "" && !ciCLIVersion.MatchString(cliVersion) {
				return withExitCode(exitConfig, fmt.Errorf("invalid --cli-version %q: must be X.Y.Z without a leading v, or latest", cliVersion))
			}
			for name, v := range map[string]string{"--rules-path": rulesPath, "--workflow-ref": workflowRef} {
				if v != "" && !ciSafeValue.MatchString(v) {
					return withExitCode(exitConfig, fmt.Errorf("invalid %s %q: allowed characters are letters, digits and ._/@:~+-", name, v))
				}
			}
			o := ciUpdateOptions{cliVersion: cliVersion, rulesPath: rulesPath, workflowRef: workflowRef, write: !dryRun && !check}
			return runCIUpdate(cmd.OutOrStdout(), argOrDot(args), o, check)
		},
	}
	cmd.Flags().StringVar(&cliVersion, "cli-version", "", "strspc release the workflows install: X.Y.Z or latest (default: keep each pin)")
	cmd.Flags().StringVar(&rulesPath, "rules-path", "", "realm directory the realm workflows pass (default: keep each path)")
	cmd.Flags().StringVar(&workflowRef, "workflow-ref", "", "ref of SteerSpec/.github the workflows call (default: keep each ref)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the changes and write nothing")
	cmd.Flags().BoolVar(&check, "check", false, "write nothing, and exit 1 when a workflow is out of date")
	return cmd
}

type ciUpdateOptions struct {
	cliVersion, rulesPath, workflowRef string
	write                              bool
}

// ciUpdateResult is what ci update found for one workflow file.
type ciUpdateResult struct {
	path    string
	current bool   // the file is what ci init writes now
	refused string // why the file isn't rewritten; "" when it can be
	want    string // what ci init writes for the file
	have    string
}

func runCIUpdate(w io.Writer, dir string, o ciUpdateOptions, check bool) error {
	var results []ciUpdateResult
	for _, f := range readManagedWorkflows(dir) {
		results = append(results, planCIUpdate(dir, f, o))
	}
	if len(results) == 0 {
		writeln(w, descStyle.Render("No workflow strspc ci init wrote under .github/workflows: run strspc ci init"))
		return nil
	}

	var root *os.Root
	if o.write {
		var err error
		if root, err = os.OpenRoot(dir); err != nil {
			return fmt.Errorf("opening %s: %w", dir, err)
		}
		defer func() { _ = root.Close() }()
	}
	var due, refused, written int
	for _, r := range results {
		switch {
		case r.refused != "":
			refused++
			writeln(w, brandStyle.Render(r.path+": not updated: "+printableText(r.refused)))
			writeUnifiedDiff(w, r.path, r.have, r.want)
			writeln(w, descStyle.Render("  To replace it with what ci init writes, run strspc ci init --force with its flags."))
		case r.current:
			writeln(w, descStyle.Render(r.path+" is current"))
		case !o.write:
			due++
			writeln(w, brandStyle.Render(r.path+": out of date"))
			writeUnifiedDiff(w, r.path, r.have, r.want)
		default:
			if err := writeCIFile(root, r.path, r.want, true); err != nil {
				return fmt.Errorf("writing %s: %w", r.path, err)
			}
			written++
			writeln(w, brandStyle.Render("Updated "+r.path))
		}
	}
	switch {
	case refused > 0:
		return withExitCode(exitViolations, fmt.Errorf("%d workflow(s) can't be updated", refused))
	case check && due > 0:
		return withExitCode(exitViolations, fmt.Errorf("%d workflow(s) out of date: run strspc ci update", due))
	case due == 0 && written == 0:
		writeln(w, brandStyle.Render("The workflows are current"))
	}
	return nil
}

// readManagedWorkflows returns the workflows under dir that bear the names ci
// init gives its files, in name order. Only those three paths are opened, so
// no other workflow is ever read. Reads go through an os.Root, and a path that
// isn't a regular file, such as a link, is left out, as readWorkflowFiles
// does.
func readManagedWorkflows(dir string) []workflowFile {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	var out []workflowFile
	for _, name := range sortedKeys(reusableKind) {
		p := workflowsDir + "/" + name
		if fi, err := root.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if data, ok := readWorkflow(root, p); ok {
			out = append(out, workflowFile{path: p, data: data})
		}
	}
	return out
}

// planCIUpdate decides what to do with f, a workflow named as ci init names
// the files it writes.
func planCIUpdate(dir string, f workflowFile, o ciUpdateOptions) ciUpdateResult {
	res := ciUpdateResult{path: f.path, have: string(f.data)}
	reusable := strings.TrimPrefix(f.path, workflowsDir+"/")
	wf, err := parseCIWorkflow(f.path, f.data)
	if err != nil || wf == nil {
		res.want = renderCIWorkflow(reusable, &ciInputs{
			Ref: ciWorkflowRef, RealmPath: ciDefaultRulesDir, Branch: detectDefaultBranch(dir), KeyEnv: ciKeySecret(defaultEvalProvider),
		})
		res.refused = "it isn't a workflow ci init wrote"
		if err != nil {
			res.refused = "it isn't YAML"
		}
		return res
	}
	old, err := ciInputsOf(wf)
	if err != nil {
		res.want = res.have
		res.refused = err.Error()
		return res
	}
	// What the file holds must be what ci init wrote for these inputs, in
	// the current template or an earlier one, or the rewrite would drop an
	// edit.
	if why := ciHandEdit(f.data, renderCIWorkflow(reusable, &old)); why != "" {
		res.want = renderCIWorkflow(reusable, &old)
		res.refused = why
		return res
	}
	// The secrets stay those the file passes (the key secret included): a
	// workflow at a ref the repository picked must never get a secret it
	// didn't have. ci init --force writes the template's.
	next := old
	if o.cliVersion != "" {
		next.CLIVersion = o.cliVersion
	}
	if o.rulesPath != "" {
		next.RealmPath = o.rulesPath
	}
	if o.workflowRef != "" {
		next.Ref = o.workflowRef
	}
	res.want = renderCIWorkflow(reusable, &next)
	if added := addedSecrets(f.data, res.want); len(added) > 0 {
		res.refused = fmt.Sprintf("the current template also passes %s, which ci update never adds to a workflow; "+
			"to pass it, run strspc ci init --force", strings.Join(added, ", "))
		return res
	}
	res.current = res.want == res.have
	return res
}

// addedSecrets returns the secrets want passes and have doesn't, sorted. The
// owner and repository a job calls come from the template only, so only the
// secrets can widen what a workflow at the file's ref receives.
func addedSecrets(have []byte, want string) []string {
	var h, w any
	if yaml.Unmarshal(have, &h) != nil || yaml.Unmarshal([]byte(want), &w) != nil {
		return nil
	}
	hs, ws := jobSecrets(h), jobSecrets(w)
	var added []string
	for name := range ws {
		if !hs[name] {
			added = append(added, name)
		}
	}
	slices.Sort(added)
	return added
}

// jobSecrets returns the secrets the jobs of a decoded workflow pass.
func jobSecrets(doc any) map[string]bool {
	out := map[string]bool{}
	jobs, _ := mapAt(doc, "jobs")
	for _, job := range jobs {
		secrets, _ := mapAt(job, "secrets")
		for name := range secrets {
			out[name] = true
		}
	}
	return out
}

// ciInputsOf returns the inputs wf holds, as ci init takes them. They come
// from a file a pull request can change, so each must be a value ci init
// would accept before it is written back into YAML.
func ciInputsOf(wf *ciWorkflow) (ciInputs, error) {
	in := ciInputs{Ref: wf.Ref, RealmPath: wf.RealmPath, Branch: wf.Branch, CLIVersion: wf.CLIVersion}
	if wf.Reusable == reusableCheck {
		var keys []string
		for _, s := range wf.Secrets {
			switch s {
			case "STRSPC_GITHUB_TOKEN":
			case jev.EnvAPIKey:
				in.TriageKey = true // beside the provider's key (evaluator.triage)
			default:
				keys = append(keys, s)
			}
		}
		// No key is what ci init --gated writes; the comparison with its
		// template then requires the note that says so (gatedKeyNotice).
		if len(keys) > 1 {
			return in, fmt.Errorf("it passes %d API key secrets; ci init writes one, or none with --gated", len(keys))
		}
		if len(keys) == 1 {
			in.KeyEnv = keys[0]
		}
	}
	values := map[string]string{"workflow ref": in.Ref}
	if wf.Reusable != reusableDepsBump {
		values["branch"] = in.Branch
	}
	if wf.Kind == ciKindRealm {
		values["path"] = in.RealmPath
	}
	if wf.Reusable == reusableCheck && in.KeyEnv != "" {
		values["secret"] = in.KeyEnv
	}
	for _, name := range sortedKeys(values) {
		if !ciSafeValue.MatchString(values[name]) {
			return in, fmt.Errorf("its %s %q isn't a value ci init writes", name, values[name])
		}
	}
	if in.CLIVersion != "" && !ciCLIVersion.MatchString(in.CLIVersion) {
		return in, fmt.Errorf("its cli-version %q isn't a value ci init writes", in.CLIVersion)
	}
	return in, nil
}

// ciHistoricSecrets are the secrets a check workflow from an earlier ci init
// may lack: they were added to the template since (STRSPC_GITHUB_TOKEN).
var ciHistoricSecrets = []string{"STRSPC_GITHUB_TOKEN"}

// ciHandEdit returns why have, a workflow file, isn't what ci init wrote for
// the inputs want was rendered with, or "" when it is. The YAML of both is
// compared, keys, values and lists alike, so a changed or added input, job
// key or step is an edit; layout and quoting are not. A secret the template
// added since is allowed to be missing (ciHistoricSecrets). Every comment in
// have must be one the template writes, so a comment of the user's own is
// an edit too.
func ciHandEdit(have []byte, want string) string {
	var h, w any
	if err := yaml.Unmarshal(have, &h); err != nil {
		return "it isn't YAML"
	}
	if err := yaml.Unmarshal([]byte(want), &w); err != nil {
		return "the template isn't YAML" // a bug: the templates are fixed
	}
	addHistoricSecrets(h, w)
	if !reflect.DeepEqual(h, w) {
		return "it holds settings ci init doesn't write"
	}
	if why := ciCommentEdit(yamlComments(string(have)), yamlComments(want)); why != "" {
		return why
	}
	return ""
}

// ciHistoricComments are the comment blocks of the current templates that an
// earlier ci init didn't write: the pull request notice (#418), and the note
// on STRSPC_GITHUB_TOKEN, added with that secret.
var ciHistoricComments = [][]string{
	yamlComments(prHeadNotice),
	{"# Optional: token for github:// rule sources in private repositories;", "# the workflow token is used when unset."},
}

// ciReplacedComments pairs a comment block an earlier ci init wrote with the
// block of the current templates that replaced it: the pull request notice
// before it named strspc-required.yml (#434). A file may hold the old block,
// whole, in place of the new one.
var ciReplacedComments = [][2][]string{
	{yamlComments(prHeadNoticeV1), yamlComments(prHeadNotice)},
}

// ciCommentEdit returns why the comments of a file, have, aren't those of a
// template, want, or "" when they are. They must be the same comments, each
// as many times, except that any block of ciHistoricComments may be missing
// whole. A comment added, removed or repeated by hand is an edit.
func ciCommentEdit(have, want []string) string {
	count := func(cs []string) map[string]int {
		m := map[string]int{}
		for _, c := range cs {
			m[c]++
		}
		return m
	}
	h, w := count(have), count(want)
	holds := func(m map[string]int, block []string) bool {
		need := count(block)
		for c, n := range need {
			if m[c] < n {
				return false
			}
		}
		return true
	}
	for _, pair := range ciReplacedComments {
		old, cur := pair[0], pair[1]
		if holds(h, old) && !holds(h, cur) && holds(w, cur) {
			for _, c := range old {
				h[c]--
			}
			for _, c := range cur {
				w[c]--
			}
		}
	}
	for _, block := range ciHistoricComments {
		if !slices.ContainsFunc(block, func(c string) bool { return h[c] > 0 }) {
			for _, c := range block {
				if w[c] > 0 {
					w[c]--
				}
			}
		}
	}
	for _, c := range sortedKeys(h) {
		if h[c] > w[c] {
			return "it holds a comment ci init doesn't write: " + c
		}
	}
	for _, c := range sortedKeys(w) {
		if w[c] > h[c] {
			return "it lacks a comment ci init writes: " + c
		}
	}
	return ""
}

// addHistoricSecrets adds to the secrets of each job of have the ones of
// ciHistoricSecrets it lacks and want passes, with want's value.
func addHistoricSecrets(have, want any) {
	hj, ok1 := mapAt(have, "jobs")
	wj, ok2 := mapAt(want, "jobs")
	if !ok1 || !ok2 {
		return
	}
	for id, wjob := range wj {
		ws, ok := mapAt(wjob, "secrets")
		if !ok {
			continue
		}
		hs, ok := mapAt(hj[id], "secrets")
		if !ok {
			continue
		}
		for _, name := range ciHistoricSecrets {
			if _, has := hs[name]; !has {
				if v, wanted := ws[name]; wanted {
					hs[name] = v
				}
			}
		}
	}
}

func mapAt(v any, key string) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	sub, ok := m[key].(map[string]any)
	return sub, ok
}

// yamlComments returns the comments of a YAML file, trimmed: from a # that
// starts a line or follows a space. The templates quote no #.
func yamlComments(text string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		for i := 0; i < len(line); i++ {
			if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				out = append(out, strings.TrimSpace(line[i:]))
				break
			}
		}
	}
	return out
}

// writeUnifiedDiff prints how have becomes want, line by line: - for a line
// only have holds, + for one only want holds, with two lines of context.
func writeUnifiedDiff(w io.Writer, path, have, want string) {
	a := strings.Split(strings.TrimSuffix(strings.ReplaceAll(have, "\r\n", "\n"), "\n"), "\n")
	b := strings.Split(strings.TrimSuffix(want, "\n"), "\n")
	writeln(w, "--- "+path)
	writeln(w, "+++ "+path+" (ci init)")
	// The diff takes len(a) x len(b) cells; a file a pull request controls
	// may hold many lines, so a large one isn't diffed.
	if len(a)*len(b) > maxDiffCells {
		writeln(w, fmt.Sprintf("(not shown: %d lines against %d, too many to compare)", len(a), len(b)))
		return
	}
	ops := diffLines(a, b)
	const context = 2
	for i, op := range ops {
		if op.kind != ' ' {
			writeln(w, string(op.kind)+printableText(op.line))
			continue
		}
		near := false
		for j := max(0, i-context); j <= min(len(ops)-1, i+context); j++ {
			if ops[j].kind != ' ' {
				near = true
				break
			}
		}
		if near {
			writeln(w, " "+printableText(op.line))
		}
	}
}

// maxDiffCells bounds the table diffLines builds: a generated workflow is
// under a hundred lines, so this leaves room for any hand edit.
const maxDiffCells = 1 << 20

type diffOp struct {
	kind byte // ' ', '-' or '+'
	line string
}

// diffLines returns a shortest edit script from a to b, by longest common
// subsequence. Workflow files are small.
func diffLines(a, b []string) []diffOp {
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var ops []diffOp
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, diffOp{'-', a[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < len(b); j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}
