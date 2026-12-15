package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/jev"
	"gopkg.in/yaml.v3"

	"github.com/spf13/cobra"
)

// ciWorkflowRef is the ref of SteerSpec/.github the generated workflows call.
// Callers outside the org pin a release tag rather than main.
const ciWorkflowRef = "v1"

// ciKinds lists the repository kinds `strspc ci init --kind` accepts.
var ciKinds = []string{"auto", "realm", "consumer"}

// prHeadNotice opens each generated workflow that gates pull requests: it runs
// on pull_request, so the pull request's own head supplies the file, and the
// pull request it gates can change or delete it (#416). It names the trusted
// gate, strspc-required.yml, and its setup (#434). It holds no format verb, so
// the templates it is joined to stay fmt-safe.
const prHeadNotice = `# This check runs on pull_request, from the pull request's own head: the pull
# request it gates can change or delete this file. For a gate a pull request
# can't forge, require SteerSpec/.github's strspc-required.yml in an
# organization ruleset and set its variables with strspc ci gate:
# ` + gateSetupURL + `
# Short of that, protect .github/workflows/** with protected-paths in
# SteerSpec/strspc-pr-review, or with code-owner review of .github/.
`

// prHeadNoticeV1 is the notice ci init wrote before it named
// strspc-required.yml. ci update replaces it; doctor reports it as outdated.
const prHeadNoticeV1 = `# This check runs on pull_request, from the pull request's own head: the pull
# request it gates can change or delete this file. To make it a gate a pull
# request can't forge, protect .github/workflows/** with one of:
#   - protected-paths in SteerSpec/strspc-pr-review
#   - code-owner review of .github/
#   - a required workflow in an organization ruleset
`

// realmWorkflowTemplate validates a Realm and its lifecycle transitions. The
// slots are the workflow ref, the realm path, the branch and the optional
// cli-version input.
const realmWorkflowTemplate = `name: strspc lint

` + prHeadNotice + `
on:
  push:
    branches: [%[3]s]
  pull_request:
    branches: [%[3]s]

permissions:
  contents: read

jobs:
  rules:
    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@%[1]s
    permissions:
      contents: read
      pull-requests: read
    with:
      path: %[2]s
      strict: true
%[4]s`

// realmDepsBumpTemplate opens a pull request when a dependency of the Realm has
// a newer release. Dependabot and Renovate cannot read realm.json. The slots
// are the workflow ref, the realm path and the optional cli-version input.
const realmDepsBumpTemplate = `name: strspc deps bump

# Opens a pull request when a dependency of this realm has a newer release.
# Dependabot and Renovate cannot read realm.json, so this does it. It never
# merges.

on:
  schedule:
    - cron: "17 6 * * *"
  workflow_dispatch:

permissions:
  contents: write
  pull-requests: write

jobs:
  bump:
    uses: SteerSpec/.github/.github/workflows/strspc-deps-bump.yml@%[1]s
    with:
      path: %[2]s
%[3]s    secrets:
      # A token with contents and pull-requests write, so the bump pull
      # request triggers this repository's checks. Add it as a repository
      # secret named STRSPC_GITHUB_TOKEN.
      STRSPC_GITHUB_TOKEN: ${{ secrets.STRSPC_GITHUB_TOKEN }}
      # Optional: read-only token for dependencies in private repositories.
      STRSPC_READ_TOKEN: ${{ secrets.STRSPC_READ_TOKEN }}
`

// consumerWorkflowTemplate checks a change against the rules in
// .strspc/config.yaml. Without the provider's API key only structural checks
// run. The slots are the workflow ref, the branch, the optional with: block
// holding the cli-version input, and the key block (ciKeyBlock): the API key
// secret, which must be a secret the reusable strspc-check.yml workflow
// declares, or the keyless note (gatedKeyNotice).
const consumerWorkflowTemplate = `name: strspc check

` + prHeadNotice + `
on:
  push:
    branches: [%[2]s]
  pull_request:
    branches: [%[2]s]

permissions:
  contents: read

jobs:
  check:
    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@%[1]s
    permissions:
      contents: read
      pull-requests: read
%[3]s    secrets:
%[4]s      # Optional: token for github:// rule sources in private repositories;
      # the workflow token is used when unset.
      STRSPC_GITHUB_TOKEN: ${{ secrets.STRSPC_GITHUB_TOKEN }}
`

// gatedKeyNotice replaces the API key secret in the check workflow ci init
// --gated writes: the organization's strspc-required gate evaluates each pull
// request with the key, so the repository's own check passing it too would
// evaluate, and bill, every change twice. It is a comment, so a file without
// the key line and without it is a hand edit, not a gated workflow.
const gatedKeyNotice = `      # No API key: the organization's strspc-required gate evaluates each pull
      # request, so this job runs structural checks only and a change is
      # evaluated, and billed, once.
`

// ciKeyBlock returns the lines under secrets: of the check workflow that pass
// keyEnv, and the Jev key when triageKey is set (evaluator.triage), or
// gatedKeyNotice when keyEnv is "" (ci init --gated): no key at all.
func ciKeyBlock(keyEnv string, triageKey bool) string {
	if keyEnv == "" {
		return gatedKeyNotice
	}
	block := fmt.Sprintf("      # Optional: without it the job runs structural checks only.\n      %[1]s: ${{ secrets.%[1]s }}\n", keyEnv)
	if triageKey {
		block += fmt.Sprintf("      # evaluator.triage: Jev, in front of the provider, with no fallback.\n      %[1]s: ${{ secrets.%[1]s }}\n", jev.EnvAPIKey)
	}
	return block
}

// ciSafeValue matches the characters allowed in values interpolated into the
// generated YAML: paths, git refs and github:// sources. It excludes
// whitespace, quotes and YAML syntax, so a value cannot add keys or jobs. It
// must not start with an indicator (@, :, ~, -) or end with a colon, which
// would make the unquoted scalar invalid or change its type.
var ciSafeValue = regexp.MustCompile(`^[A-Za-z0-9._/]([A-Za-z0-9._/@:~+-]*[A-Za-z0-9._/@~+-])?$`)

// ciCLIVersion matches what the setup-strspc action installs: a bare release
// version without a leading v, or latest.
var ciCLIVersion = regexp.MustCompile(`^(latest|(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*))$`)

// ciFile is one file `strspc ci init` writes, relative to the target directory.
type ciFile struct {
	path    string
	content string
}

func newCIInitCmd() *cobra.Command {
	var (
		kind        string
		rulesPath   string
		rulesSource string
		workflowRef string
		cliVersion  string
		provider    string
		noDepsBump  bool
		gated       bool
		branch      string
		force       bool
		dryRun      bool
	)

	cmd := &cobra.Command{
		Use:   "init [path]",
		Short: "Add the SteerSpec rule workflows to a repository's CI",
		Long: `Write the GitHub Actions workflow that runs SteerSpec in CI.

A realm repository (one with rules/realm.json) gets a workflow that validates
the realm, lints its entities and checks lifecycle transitions on pull requests.
Any other repository gets a .strspc/config.yaml and a workflow that checks
changes against the rules it consumes; without the API key secret of its
--provider (` + ciKeySecret(defaultEvalProvider) + ` for ` + defaultEvalProvider + `) the check runs structural checks only. In a repository the organization's trusted
strspc gate (strspc-required.yml) covers, --gated leaves the key out: the gate
evaluates each pull request, so the repository's own check stays structural
and a change is evaluated, and billed, once.

Existing files are never overwritten without --force, which regenerates them
from the flags given: repeat --cli-version to keep a pinned release. A check
workflow --gated wrote stays keyless under --force; --gated=false puts the key
back.

Examples:
  strspc ci init
  strspc ci init --kind consumer --rules-source github://acme/specs@v1.0.0/rules
  strspc ci init --cli-version 1.24.0 --force
  strspc ci init --kind consumer --gated
  strspc ci init --dry-run ./my-project`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			targetDir := "."
			if len(args) > 0 {
				targetDir = args[0]
			}

			kind = strings.ToLower(strings.TrimSpace(kind))
			if !slices.Contains(ciKinds, kind) {
				return fmt.Errorf("unknown kind %q: must be one of %s", kind, strings.Join(ciKinds, ", "))
			}
			if kind == "auto" {
				kind = detectCIKind(targetDir, rulesPath)
			}

			for name, v := range map[string]string{"--rules-path": rulesPath, "--rules-source": rulesSource, "--workflow-ref": workflowRef, "--branch": branchOrMain(branch)} {
				if !ciSafeValue.MatchString(v) {
					return fmt.Errorf("invalid %s %q: allowed characters are letters, digits and ._/@:~+-; it must start with a letter, digit, . or / and must not end with a colon", name, v)
				}
			}
			provider = strings.ToLower(strings.TrimSpace(provider))
			if !slices.Contains(aiProviderNames(), provider) {
				return fmt.Errorf("unknown --provider %q: must be one of %s", provider, strings.Join(aiProviderNames(), ", "))
			}
			if cliVersion != "" && !ciCLIVersion.MatchString(cliVersion) {
				return fmt.Errorf("invalid --cli-version %q: must be X.Y.Z without a leading v, or latest", cliVersion)
			}

			if branch == "" {
				branch = detectDefaultBranch(targetDir)
			}
			var err error
			depsBump := kind == "realm" && !noDepsBump && realmHasDependencies(targetDir, rulesPath)
			// --gated sticks: --force keeps a keyless gated check workflow
			// keyless unless --gated=false is given, so regenerating doesn't
			// bring the double billing back.
			keptGated := false
			if kind == ciKindConsumer && force && !gated && !cmd.Flags().Changed("gated") {
				if keptGated, err = isGatedCheckWorkflow(targetDir); err != nil {
					return fmt.Errorf("reading the existing check workflow: %w", err)
				}
				gated = keptGated
			}
			// Only --force replaces an existing config: without it, the
			// usual refusal of an existing file comes first.
			var triage *triageConfig
			if kind == ciKindConsumer && force {
				if triage, err = existingTriage(cmd.Context(), targetDir); err != nil {
					return err
				}
			}
			files := ciFiles(kind, provider, rulesPath, rulesSource, workflowRef, branch, cliVersion, depsBump, gated, triage)

			for _, f := range files {
				if err := checkCIDest(targetDir, f.path, force); err != nil {
					return err
				}
			}

			w := cmd.OutOrStdout()
			var root *os.Root
			if !dryRun {
				if err := os.MkdirAll(targetDir, 0o755); err != nil {
					return fmt.Errorf("creating %s: %w", targetDir, err)
				}
				if root, err = os.OpenRoot(targetDir); err != nil {
					return fmt.Errorf("opening %s: %w", targetDir, err)
				}
				defer func() { _ = root.Close() }()
			}
			for _, f := range files {
				dest := filepath.Join(targetDir, f.path)
				if dryRun {
					writeln(w, brandStyle.Render("Would write "+dest))
					writeln(w, f.content)
					continue
				}
				// All filesystem access goes through root, which refuses any
				// path that escapes targetDir via a symlink, closing the gap
				// between the check above and the write.
				if err := root.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
					return fmt.Errorf("creating %s: %w", filepath.Dir(dest), err)
				}
				if err := writeCIFile(root, f.path, f.content, force); err != nil {
					return fmt.Errorf("writing %s: %w", dest, err)
				}
				writeln(w, brandStyle.Render("Wrote "+dest))
			}

			if !dryRun && hasPRReviewCaller(targetDir) {
				writeln(w)
				writeln(w, descStyle.Render(prReviewHint))
			}
			if !dryRun && depsBump {
				writeln(w)
				writeln(w, descStyle.Render("Add a STRSPC_GITHUB_TOKEN repository secret (contents and pull-requests write) so dependency bump pull requests trigger checks."))
			}
			if keptGated {
				writeln(w)
				writeln(w, descStyle.Render("Kept the check workflow keyless, as ci init --gated wrote it: pass --gated=false with --force to put the API key back."))
			}
			if !dryRun && kind == "consumer" {
				writeln(w)
				if gated {
					writeln(w, descStyle.Render("The check passes no API key: the organization's strspc-required gate evaluates each pull request. Set the gate's variables with strspc ci gate."))
				} else {
					writeln(w, descStyle.Render("Add an "+ciKeySecret(provider)+" repository secret to enable AI evaluation."))
					if p := lookupEvalProvider(provider); p.workflowSince != "" && workflowRefBelow(workflowRef, p.workflowSince) {
						writeln(w, descStyle.Render(fmt.Sprintf("SteerSpec/.github's strspc-check.yml accepts the %s secret from v%s; --workflow-ref %s is older, so the check can't pass it.",
							p.keyEnv, p.workflowSince, workflowRef)))
					}
				}
			}
			if !dryRun {
				writeln(w)
				writeln(w, descStyle.Render("To make these checks a gate a pull request can't change, see strspc ci gate."))
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&kind, "kind", "auto", "repository kind: auto|realm|consumer (auto = realm if rules/realm.json exists)")
	cmd.Flags().StringVar(&rulesPath, "rules-path", "rules/", "realm directory (realm kind)")
	cmd.Flags().StringVar(&rulesSource, "rules-source", defaultCoreSource, "rule source written to .strspc/config.yaml (consumer kind)")
	cmd.Flags().StringVar(&workflowRef, "workflow-ref", ciWorkflowRef, "ref of SteerSpec/.github the workflow calls")
	cmd.Flags().StringVar(&cliVersion, "cli-version", "", "strspc release the workflow installs: X.Y.Z or latest (default: with a --workflow-ref of SteerSpec/.github v1.10.0 or later, v1 included, the STRSPC_CLI_VERSION repository or organization variable, else latest; older refs install latest)")
	cmd.Flags().StringVar(&branch, "branch", "", "branch the workflow runs for (default: the repository's default branch, else main)")
	cmd.Flags().BoolVar(&noDepsBump, "no-deps-bump", false, "do not write the dependency bump workflow (realm kind; written only when the realm declares dependencies)")
	cmd.Flags().StringVar(&provider, "provider", defaultEvalProvider, "evaluator provider the config names and whose API key secret the check workflow passes (consumer kind): "+strings.Join(aiProviderNames(), "|")+experimentalNote())
	cmd.Flags().BoolVar(&gated, "gated", false, "pass no API key: the organization's strspc-required gate evaluates each pull request (consumer kind)")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing files")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the files instead of writing them")

	return cmd
}

// prReviewHint is printed after writing when the repository runs
// strspc-pr-review: the workflows it just wrote run from the pull request's
// head, so the pull request can change them unless they are protected.
const prReviewHint = "This repository runs SteerSpec/strspc-pr-review: add .github/workflows/** to its protected-paths, so a pull request can't change the checks that gate it."

// prReviewRepo is the repository whose action or reusable workflow a
// strspc-pr-review caller uses.
const prReviewRepo = "steerspec/strspc-pr-review"

// branchOrMain returns b, or main when b is empty (validated before detection).
func branchOrMain(b string) string {
	if b == "" {
		return "main"
	}
	return b
}

// detectDefaultBranch returns the repository's default branch from
// origin/HEAD, or main when it cannot be determined.
func detectDefaultBranch(dir string) string {
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD").Output()
	if err != nil {
		return "main"
	}
	if b := strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/"); ciSafeValue.MatchString(b) {
		return b
	}
	return "main"
}

// detectCIKind returns "realm" when the repository holds a realm manifest
// under rulesPath, "consumer" otherwise.
func detectCIKind(dir, rulesPath string) string {
	if _, err := os.Stat(filepath.Join(dir, rulesPath, "realm.json")); err == nil {
		return "realm"
	}
	return "consumer"
}

// realmHasDependencies reports whether the realm manifest under rulesPath
// declares at least one dependency; only then is there anything to bump.
func realmHasDependencies(dir, rulesPath string) bool {
	data, err := os.ReadFile(filepath.Join(dir, rulesPath, "realm.json"))
	if err != nil {
		return false
	}
	var m struct {
		Dependencies []json.RawMessage `json:"dependencies"`
	}
	return json.Unmarshal(data, &m) == nil && len(m.Dependencies) > 0
}

// errNotRegularWorkflow and errUnreadableWorkflow refuse an existing check
// workflow ci init --force can't read safely.
var (
	errNotRegularWorkflow = errors.New("is not a regular file")
	errUnreadableWorkflow = fmt.Errorf("can't be read, or is larger than %d bytes", maxWorkflowFile)
)

// isGatedCheckWorkflow reports whether the check workflow in dir is one ci
// init --gated wrote: it carries gatedKeyNotice and passes no API key. It is
// read through an os.Root, so a link out of dir is never followed; a file
// that isn't there, isn't a regular file reached inside dir, or isn't a
// workflow ci init wrote, isn't gated.
func isGatedCheckWorkflow(dir string) (bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("opening %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	rel := filepath.Join(".github", "workflows", reusableCheck)
	if err := checkCIDest(dir, rel, true); err != nil {
		return false, fmt.Errorf("checking %s: %w", rel, err) // a link on the way: refused, as the write would be
	}
	// As ci update reads it (readManagedWorkflows): a regular file only, so
	// a FIFO or a device can't block the run, and no more than
	// maxWorkflowFile. Either is refused, as --force would overwrite it.
	slash := workflowsDir + "/" + reusableCheck
	data, err := readWorkflowFile(root, slash)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("%s: %w", filepath.Join(dir, rel), err)
	}
	wf, err := parseCIWorkflow(slash, data)
	if err != nil || wf == nil || wf.Reusable != reusableCheck {
		return false, nil //nolint:nilerr // not a workflow ci init wrote: not gated
	}
	if slices.ContainsFunc(wf.Secrets, func(s string) bool { return s != "STRSPC_GITHUB_TOKEN" }) {
		return false, nil
	}
	lf := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.Contains(lf, gatedKeyNotice), nil
}

// ciFiles returns the files to write for a repository kind. An empty
// cliVersion leaves the input out, so the workflow's own default applies.
// gated leaves the API key out of the check workflow.
// triage, the evaluator.triage of the config ci init replaces, is kept in the
// new one, and the check workflow then passes the Jev key too.
func ciFiles(kind, provider, rulesPath, rulesSource, workflowRef, branch, cliVersion string, depsBump, gated bool, triage *triageConfig) []ciFile {
	in := ciInputs{Ref: workflowRef, RealmPath: rulesPath, Branch: branch, CLIVersion: cliVersion, KeyEnv: ciKeySecret(provider), TriageKey: triage != nil}
	if gated {
		in.KeyEnv = ""
	}
	if kind == "realm" {
		files := []ciFile{{
			path:    filepath.Join(".github", "workflows", reusableLint),
			content: renderCIWorkflow(reusableLint, &in),
		}}
		if depsBump {
			files = append(files, ciFile{
				path:    filepath.Join(".github", "workflows", reusableDepsBump),
				content: renderCIWorkflow(reusableDepsBump, &in),
			})
		}
		return files
	}
	return []ciFile{
		{
			path:    filepath.Join(".strspc", "config.yaml"),
			content: withTriageBlock(renderConfig(rulesSource, provider), triage),
		},
		{
			path:    filepath.Join(".strspc", ".gitignore"),
			content: strspcGitignore,
		},
		{
			path:    filepath.Join(".github", "workflows", reusableCheck),
			content: renderCIWorkflow(reusableCheck, &in),
		},
	}
}

// ciInputs are the values ci init writes into a workflow: the ones its flags
// set, and the API key secret a check workflow passes, "" for none (--gated).
// TriageKey adds the Jev key beside it, for a config with evaluator.triage.
type ciInputs struct {
	Ref, RealmPath, Branch, CLIVersion, KeyEnv string
	TriageKey                                  bool
}

// renderCIWorkflow returns the workflow ci init writes to call reusable, one
// of the strspc-*.yml workflows of SteerSpec/.github, with in. An empty
// CLIVersion leaves the input out, so the workflow's own default applies.
func renderCIWorkflow(reusable string, in *ciInputs) string {
	var versionInput string
	if in.CLIVersion != "" {
		versionInput = fmt.Sprintf("      cli-version: %s\n", in.CLIVersion)
	}
	switch reusable {
	case reusableLint:
		return fmt.Sprintf(realmWorkflowTemplate, in.Ref, in.RealmPath, in.Branch, versionInput)
	case reusableDepsBump:
		return fmt.Sprintf(realmDepsBumpTemplate, in.Ref, in.RealmPath, versionInput)
	}
	var withBlock string
	if versionInput != "" {
		withBlock = "    with:\n" + versionInput
	}
	return fmt.Sprintf(consumerWorkflowTemplate, in.Ref, in.Branch, withBlock, ciKeyBlock(in.KeyEnv, in.TriageKey))
}

func newCICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ci",
		Short: "Manage SteerSpec CI integration",
		Long:  "Commands that wire SteerSpec rule checks into a repository's CI.",
	}
	cmd.AddCommand(newCIInitCmd(), newCIUpdateCmd(), newCIGateCmd())
	return cmd
}

// checkCIDest rejects a destination that is, or sits under, a symlink, and an
// existing file unless force is set. A cloned repository may carry symlinks
// that would redirect the write outside targetDir.
func checkCIDest(targetDir, rel string, force bool) error {
	cur := targetDir
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("accessing %s: %w", cur, err)
		}
		if isLinkEntry(cur, fi.Mode()) {
			return fmt.Errorf("%s is a symlink — refusing to write through it", cur)
		}
	}
	if !force {
		return fmt.Errorf("%s already exists — use --force to overwrite", rel)
	}
	return nil
}

// writeCIFile creates path inside root exclusively unless force is set, in
// which case it truncates an existing file.
//
// With force, the file is opened without truncating and without blocking
// (openNoBlock), and truncated only once the opened handle is known to be a
// regular file: a FIFO there would otherwise block the open for good, and a
// device be written to. Either is refused with errNotRegularWorkflow.
func writeCIFile(root *os.Root, path, content string, force bool) error {
	if !force {
		f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return fmt.Errorf("creating %s: %w", path, err)
		}
		if err := openedIsPath(root, path, f); err != nil {
			_ = f.Close()
			return err
		}
		return writeAndClose(f, content)
	}
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|openNoBlock, 0o644)
	if err != nil {
		if isNoReader(err) {
			return fmt.Errorf("%s %w", path, errNotRegularWorkflow)
		}
		return fmt.Errorf("opening %s: %w", path, err)
	}
	if err := openedIsPath(root, path, f); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return fmt.Errorf("truncating %s: %w", path, err)
	}
	return writeAndClose(f, content)
}

// afterOpen runs between opening a file and checking it (openedIsPath).
// Tests set it to change the path in that window; it does nothing otherwise.
var afterOpen = func(string) {}

// openedIsPath checks f, just opened as path inside root, before anything is
// written to it: it must be a regular file, and path must name that same
// file itself, not through a link. os.Root follows a link that stays inside
// the root, and the destination may have been checked earlier
// (checkCIDest) and changed since, so the check is made on the opened
// handle: its file is compared (os.SameFile) with what Lstat finds at path
// now. A link at path, or a file put there in place of the one opened, is
// refused. This holds on every platform, Windows included, where
// os.SameFile compares the volume and file index.
func openedIsPath(root *os.Root, path string, f *os.File) error {
	afterOpen(path)
	opened, err := f.Stat()
	if err != nil {
		return fmt.Errorf("looking at %s: %w", path, err)
	}
	if !opened.Mode().IsRegular() {
		return fmt.Errorf("%s %w", path, errNotRegularWorkflow)
	}
	at, err := root.Lstat(path)
	if err != nil {
		return fmt.Errorf("looking at %s: %w", path, err)
	}
	if isLinkEntry(filepath.Join(root.Name(), path), at.Mode()) || !os.SameFile(opened, at) {
		return fmt.Errorf("%s %w", path, errNotOpenedPath)
	}
	return nil
}

// errNotOpenedPath marks a destination that is a link, or was replaced
// while it was being opened.
var errNotOpenedPath = errors.New("is a link or changed while it was opened — refusing to write through it")

// writeAndClose writes content to f, at its start, and closes it.
func writeAndClose(f *os.File, content string) error {
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing %s: %w", f.Name(), err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", f.Name(), err)
	}
	return nil
}

// existingTriage returns the evaluator.triage of the .strspc/config.yaml
// under dir that ci init --force replaces, nil when there is no config or it
// has no triage. Nothing of the file is trusted before it passes what every
// command checks first: a config that doesn't parse is refused, since it
// may hold a triage --force would lose; one with a triage is validated
// against config.v1 (validateConfig, SEC-006) and refused when check would
// refuse it, its own evaluator.provider included, rather than rewritten
// under the provider ci init writes.
func existingTriage(ctx context.Context, dir string) (*triageConfig, error) {
	p := filepath.Join(dir, ".strspc", "config.yaml")
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return nil, nil //nolint:nilerr // nothing to keep; checkCIDest reports what it can't write through
	}
	raw, err := readStrspcConfig(dir)
	if err != nil {
		return nil, fmt.Errorf("reading %s to keep its evaluator.triage: %w", p, err)
	}
	var probe struct {
		Evaluator struct {
			Triage any `yaml:"triage"`
		} `yaml:"evaluator"`
	}
	if err := yaml.Unmarshal(raw, &probe); err != nil {
		return nil, fmt.Errorf("%s doesn't parse, so ci init --force can't tell whether it would lose an evaluator.triage: fix or remove it first: %w", p, err)
	}
	if probe.Evaluator.Triage == nil {
		return nil, nil
	}
	cfg, err := loadStrspcConfig(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("keeping evaluator.triage of %s: %w", p, err)
	}
	if err := checkTriage(cfg.Evaluator.Triage, cfg.Evaluator.Provider); err != nil {
		return nil, fmt.Errorf("keeping evaluator.triage of %s: %w", p, err)
	}
	return cfg.Evaluator.Triage, nil
}

// withTriageBlock adds t to config, a config.yaml renderConfig wrote, under
// evaluator. t has passed checkTriage, so each value is safe in YAML.
func withTriageBlock(config string, t *triageConfig) string {
	if t == nil {
		return config
	}
	var b strings.Builder
	b.WriteString("  triage:                 # Jev in front of the provider; needs " + jev.EnvAPIKey + "\n")
	b.WriteString("    provider: " + triageProviderJev + "\n")
	if m := strings.TrimSpace(t.Model); m != "" {
		b.WriteString("    model: " + m + "\n")
	}
	if t.Threshold != nil {
		b.WriteString("    threshold: " + strconv.FormatFloat(*t.Threshold, 'g', -1, 64) + "\n")
	}
	const anchor = "\n\n# Local cache settings"
	return strings.Replace(config, anchor, "\n"+strings.TrimSuffix(b.String(), "\n")+anchor, 1)
}

// workflowRefTag matches a --workflow-ref that is a release tag of
// SteerSpec/.github: v<major>.<minor>, with an optional .<patch>.
var workflowRefTag = regexp.MustCompile(`^v(\d+)\.(\d+)(?:\.(\d+))?$`)

// workflowRefBelow reports whether ref, a --workflow-ref, is a release tag
// older than since (X.Y.Z). A major tag such as v1 follows the latest
// release of that major, and a branch or a commit can't be told apart from
// a later release, so neither counts as older.
func workflowRefBelow(ref, since string) bool {
	m := workflowRefTag.FindStringSubmatch(ref)
	if m == nil {
		return false
	}
	patch := m[3]
	if patch == "" {
		patch = "0"
	}
	v, err := semver.StrictNewVersion(m[1] + "." + m[2] + "." + patch)
	if err != nil {
		return false
	}
	first, err := semver.StrictNewVersion(since)
	if err != nil {
		return false
	}
	return v.LessThan(first)
}
