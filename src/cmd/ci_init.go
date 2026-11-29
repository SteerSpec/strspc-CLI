package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// ciWorkflowRef is the ref of SteerSpec/.github the generated workflows call.
// Callers outside the org pin a release tag rather than main.
const ciWorkflowRef = "v1"

// ciKinds lists the repository kinds `strspc ci init --kind` accepts.
var ciKinds = []string{"auto", "realm", "consumer"}

// prHeadNotice opens each generated workflow that gates pull requests: it runs
// on pull_request, so the pull request's own head supplies the file, and the
// pull request it gates can change or delete it (#416). It holds no format
// verb, so the templates it is joined to stay fmt-safe.
const prHeadNotice = `# This check runs on pull_request, from the pull request's own head: the pull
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
// holding the cli-version input, and the API key secret, which must be one
// strspc-check.yml declares.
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
      # Optional: without it the job runs structural checks only.
      %[4]s: ${{ secrets.%[4]s }}
      # Optional: token for github:// rule sources in private repositories;
      # the workflow token is used when unset.
      STRSPC_GITHUB_TOKEN: ${{ secrets.STRSPC_GITHUB_TOKEN }}
`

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
		noDepsBump  bool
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
changes against the rules it consumes; without an ` + ciKeySecret() + ` secret the
check runs structural checks only.

Existing files are never overwritten without --force, which regenerates them
from the flags given: repeat --cli-version to keep a pinned release.

Examples:
  strspc ci init
  strspc ci init --kind consumer --rules-source github://acme/specs@v1.0.0/rules
  strspc ci init --cli-version 1.24.0 --force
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
			if cliVersion != "" && !ciCLIVersion.MatchString(cliVersion) {
				return fmt.Errorf("invalid --cli-version %q: must be X.Y.Z without a leading v, or latest", cliVersion)
			}

			if branch == "" {
				branch = detectDefaultBranch(targetDir)
			}
			depsBump := kind == "realm" && !noDepsBump && realmHasDependencies(targetDir, rulesPath)
			files := ciFiles(kind, rulesPath, rulesSource, workflowRef, branch, cliVersion, depsBump)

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
				var err error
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
			if !dryRun && kind == "consumer" {
				writeln(w)
				writeln(w, descStyle.Render("Add an "+ciKeySecret()+" repository secret to enable AI evaluation."))
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&kind, "kind", "auto", "repository kind: auto|realm|consumer (auto = realm if rules/realm.json exists)")
	cmd.Flags().StringVar(&rulesPath, "rules-path", "rules/", "realm directory (realm kind)")
	cmd.Flags().StringVar(&rulesSource, "rules-source", defaultCoreSource, "rule source written to .strspc/config.yaml (consumer kind)")
	cmd.Flags().StringVar(&workflowRef, "workflow-ref", ciWorkflowRef, "ref of SteerSpec/.github the workflow calls")
	cmd.Flags().StringVar(&cliVersion, "cli-version", "", "strspc release the workflow installs: X.Y.Z or latest (default: latest)")
	cmd.Flags().StringVar(&branch, "branch", "", "branch the workflow runs for (default: the repository's default branch, else main)")
	cmd.Flags().BoolVar(&noDepsBump, "no-deps-bump", false, "do not write the dependency bump workflow (realm kind; written only when the realm declares dependencies)")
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

// maxWorkflowFile bounds the workflow files hasPRReviewCaller reads.
const maxWorkflowFile = 1 << 20

// hasPRReviewCaller reports whether a workflow under dir/.github/workflows
// uses SteerSpec/strspc-pr-review, as a job's reusable workflow or a step's
// action. The files are parsed, so a comment or a string that merely names
// the repository doesn't count. A file that can't be read or parsed is
// skipped: the result only decides whether a hint is printed.
func hasPRReviewCaller(dir string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), ".github/workflows")
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		if workflowUsesPRReview(root, ".github/workflows/"+name) {
			return true
		}
	}
	return false
}

// workflowUsesPRReview reports whether the workflow at path in root uses
// strspc-pr-review in a job or a step.
func workflowUsesPRReview(root *os.Root, path string) bool {
	f, err := root.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxWorkflowFile+1))
	if err != nil || len(data) > maxWorkflowFile {
		return false
	}
	var wf struct {
		Jobs map[string]struct {
			Uses  string `yaml:"uses"`
			Steps []struct {
				Uses string `yaml:"uses"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if yaml.Unmarshal(data, &wf) != nil {
		return false
	}
	for _, job := range wf.Jobs {
		if usesPRReview(job.Uses) {
			return true
		}
		for _, step := range job.Steps {
			if usesPRReview(step.Uses) {
				return true
			}
		}
	}
	return false
}

// usesPRReview reports whether a uses: value names strspc-pr-review, at any
// ref and path: owner/repo[/path]@ref, compared without case as GitHub does.
func usesPRReview(uses string) bool {
	ref, _, _ := strings.Cut(strings.TrimSpace(uses), "@")
	parts := strings.SplitN(ref, "/", 3)
	return len(parts) >= 2 && strings.EqualFold(parts[0]+"/"+parts[1], prReviewRepo)
}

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

// ciFiles returns the files to write for a repository kind. An empty
// cliVersion leaves the input out, so the workflow's own default applies.
func ciFiles(kind, rulesPath, rulesSource, workflowRef, branch, cliVersion string, depsBump bool) []ciFile {
	var versionInput string
	if cliVersion != "" {
		versionInput = fmt.Sprintf("      cli-version: %s\n", cliVersion)
	}
	if kind == "realm" {
		files := []ciFile{{
			path:    filepath.Join(".github", "workflows", "strspc-lint.yml"),
			content: fmt.Sprintf(realmWorkflowTemplate, workflowRef, rulesPath, branch, versionInput),
		}}
		if depsBump {
			files = append(files, ciFile{
				path:    filepath.Join(".github", "workflows", "strspc-deps-bump.yml"),
				content: fmt.Sprintf(realmDepsBumpTemplate, workflowRef, rulesPath, versionInput),
			})
		}
		return files
	}
	var withBlock string
	if versionInput != "" {
		withBlock = "    with:\n" + versionInput
	}
	return []ciFile{
		{
			path:    filepath.Join(".strspc", "config.yaml"),
			content: renderConfig(rulesSource, defaultEvalProvider),
		},
		{
			path:    filepath.Join(".strspc", ".gitignore"),
			content: strspcGitignore,
		},
		{
			path:    filepath.Join(".github", "workflows", "strspc-check.yml"),
			content: fmt.Sprintf(consumerWorkflowTemplate, workflowRef, branch, withBlock, ciKeySecret()),
		},
	}
}

func newCICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ci",
		Short: "Manage SteerSpec CI integration",
		Long:  "Commands that wire SteerSpec rule checks into a repository's CI.",
	}
	cmd.AddCommand(newCIInitCmd())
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
		if fi.Mode()&os.ModeSymlink != 0 {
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
func writeCIFile(root *os.Root, path, content string, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE
	if force {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	f, err := root.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
