package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	pathpkg "path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The workflows `strspc ci init` writes call a reusable workflow of
// SteerSpec/.github and pass it the inputs ci init was given. This file reads
// them back, so doctor can compare a repository's workflows with what the
// running binary would write, and `strspc ci update` can regenerate them from
// the same inputs.

// maxWorkflowFile bounds the workflow files read from .github/workflows.
const maxWorkflowFile = 1 << 20

// workflowsDir is where GitHub Actions reads a repository's workflows.
const workflowsDir = ".github/workflows"

// workflowFile is one workflow file of a repository.
type workflowFile struct {
	path string // below the repository, slash-separated
	data []byte
}

// readWorkflowFiles returns the *.yml and *.yaml files directly in
// dir/.github/workflows, in name order. Everything is read through an
// os.Root, so neither a linked file nor a path leaving dir is followed; such a
// file, one larger than maxWorkflowFile, or one that can't be read is left
// out. A repository without the directory has none.
func readWorkflowFiles(dir string) []workflowFile {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), workflowsDir)
	if err != nil {
		return nil
	}
	var out []workflowFile
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		if data, ok := readWorkflow(root, workflowsDir+"/"+name); ok {
			out = append(out, workflowFile{path: workflowsDir + "/" + name, data: data})
		}
	}
	return out
}

func readWorkflow(root *os.Root, path string) ([]byte, bool) {
	data, err := readWorkflowFile(root, path)
	return data, err == nil
}

// readWorkflowFile reads the workflow at path below root: opened without
// blocking (openNoBlock), so a FIFO can't hang the read, then judged on the
// opened handle, so nothing can be swapped in between. A file that isn't
// regular is errNotRegularWorkflow; one that can't be read, or is larger
// than maxWorkflowFile, errUnreadableWorkflow; one that isn't there wraps
// fs.ErrNotExist.
func readWorkflowFile(root *os.Root, path string) ([]byte, error) {
	f, err := root.OpenFile(path, os.O_RDONLY|openNoBlock, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("opening %s: %w", path, err)
		}
		return nil, fmt.Errorf("opening %s: %w: %w", path, errUnreadableWorkflow, err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("looking at %s: %w: %w", path, errUnreadableWorkflow, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s %w", path, errNotRegularWorkflow)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxWorkflowFile+1))
	if err != nil || len(data) > maxWorkflowFile {
		return nil, fmt.Errorf("%s %w", path, errUnreadableWorkflow)
	}
	return data, nil
}

// Reusable workflows of SteerSpec/.github that ci init's files call.
const (
	reusableLint      = "strspc-lint.yml"
	reusableCheck     = "strspc-check.yml"
	reusableDepsBump  = "strspc-deps-bump.yml"
	ciKindRealm       = "realm"
	ciKindConsumer    = "consumer"
	ciDefaultRulesDir = "rules/"
)

// reusableName is the workflow name: ci init gives the file calling each
// reusable workflow. With the file name, it tells a workflow ci init wrote
// from a hand-written one that calls the same reusable workflow.
var reusableName = map[string]string{
	reusableLint:     "strspc lint",
	reusableDepsBump: "strspc deps bump",
	reusableCheck:    "strspc check",
}

// reusableJob is the ID of the one job ci init's file gives each reusable
// workflow.
var reusableJob = map[string]string{
	reusableLint:     "rules",
	reusableDepsBump: "bump",
	reusableCheck:    "check",
}

// reusableKind is the repository kind each reusable workflow serves.
var reusableKind = map[string]string{
	reusableLint:     ciKindRealm,
	reusableDepsBump: ciKindRealm,
	reusableCheck:    ciKindConsumer,
}

// reusableUses matches a job's uses: of one of SteerSpec/.github's reusable
// workflows, capturing its file name and ref. Owner, repository and file
// name are matched in any case, so STRSPC-CHECK.YAML is the same file.
var reusableUses = regexp.MustCompile(`^\s*(?i:steerspec/\.github)/\.github/workflows/((?i:strspc-[a-z0-9-]+\.ya?ml))@(\S+)\s*$`)

// ciWorkflow is a workflow that calls one of the reusable workflows ci init
// writes callers for, read back into ci init's inputs.
type ciWorkflow struct {
	// Path is the file below the repository, slash-separated.
	Path string
	// Reusable is the reusable workflow called: strspc-lint.yml,
	// strspc-check.yml or strspc-deps-bump.yml.
	Reusable string
	// Kind is the repository kind ci init writes it for: realm or consumer.
	Kind string
	// Ref is the ref of SteerSpec/.github after the @ (--workflow-ref).
	Ref string
	// CLIVersion is the cli-version input (--cli-version), "" when the
	// workflow leaves it to the reusable workflow's default.
	CLIVersion string
	// RealmPath is the path input (--rules-path) of a realm workflow.
	RealmPath string
	// Branch is the first branch the workflow runs for (--branch).
	Branch string
	// Secrets lists the secrets the job passes, sorted.
	Secrets []string
	// Notice reports whether the file carries the pull request notice ci init
	// writes at the top of the workflows that gate pull requests (prHeadNotice).
	Notice bool
	// OldNotice reports whether it carries the notice an earlier ci init
	// wrote instead (prHeadNoticeV1), which doesn't name strspc-required.yml.
	OldNotice bool
	// Gated reports whether a check workflow carries the note ci init --gated
	// writes in place of the API key (gatedKeyNotice).
	Gated bool
}

// parseCIWorkflow reads the workflow at path, whose content is data, back into
// ci init's inputs. It returns nil for a workflow ci init didn't write: one
// whose file isn't named after the reusable workflow it calls
// (.github/workflows/strspc-lint.yml for strspc-lint.yml), whose name: isn't
// the one ci init gives it, that holds another job than the one ci init
// writes (rules, check or bump), or where no job calls one of the reusable
// workflows ci init writes callers for. A hand-written workflow that calls
// them is the repository's own, and is neither checked against ci init's
// output nor regenerated. It returns an error when data isn't YAML. When
// several jobs call one, the first in file order is read.
func parseCIWorkflow(path string, data []byte) (*ciWorkflow, error) {
	var doc struct {
		Name string `yaml:"name"`
		On   struct {
			Push struct {
				Branches []string `yaml:"branches"`
			} `yaml:"push"`
			PullRequest struct {
				Branches []string `yaml:"branches"`
			} `yaml:"pull_request"`
		} `yaml:"on"`
		Jobs yaml.Node `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if doc.Jobs.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 1; i < len(doc.Jobs.Content); i += 2 {
		var job struct {
			Uses    string         `yaml:"uses"`
			With    map[string]any `yaml:"with"`
			Secrets map[string]any `yaml:"secrets"`
		}
		if doc.Jobs.Content[i].Decode(&job) != nil {
			continue
		}
		m := reusableUses.FindStringSubmatch(job.Uses)
		if m == nil {
			continue
		}
		name := reusableFileName(m[1])
		kind, ok := reusableKind[name]
		if !ok || pathpkg.Base(path) != name || doc.Name != reusableName[name] ||
			len(doc.Jobs.Content) != 2 || doc.Jobs.Content[0].Value != reusableJob[name] {
			return nil, nil
		}
		wf := &ciWorkflow{
			Path: path, Reusable: name, Kind: kind, Ref: m[2],
			CLIVersion: scalarString(job.With["cli-version"]),
			RealmPath:  scalarString(job.With["path"]),
		}
		lf := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		wf.Notice = bytes.Contains(lf, []byte(prHeadNotice))
		wf.OldNotice = !wf.Notice && bytes.Contains(lf, []byte(prHeadNoticeV1))
		wf.Gated = name == reusableCheck && bytes.Contains(lf, []byte(gatedKeyNotice))
		if b := slices.Concat(doc.On.Push.Branches, doc.On.PullRequest.Branches); len(b) > 0 {
			wf.Branch = b[0]
		}
		for k := range job.Secrets {
			wf.Secrets = append(wf.Secrets, k)
		}
		slices.Sort(wf.Secrets)
		return wf, nil
	}
	return nil, nil
}

// scalarString returns a YAML scalar as written, "" for none.
func scalarString(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// readCIWorkflows returns the workflows under dir/.github/workflows that ci
// init writes, read back into its inputs. A file that isn't YAML is left out.
func readCIWorkflows(dir string) []*ciWorkflow {
	var out []*ciWorkflow
	for _, f := range readWorkflowFiles(dir) {
		if wf, err := parseCIWorkflow(f.path, f.data); err == nil && wf != nil {
			out = append(out, wf)
		}
	}
	return out
}

// prReviewCaller is a step or job of a workflow that uses
// SteerSpec/strspc-pr-review.
type prReviewCaller struct {
	// Path is the workflow file, slash-separated.
	Path string
	// ProtectedPaths is the protected-paths input as written, which may be an
	// expression such as ${{ vars.X }}; "" when it isn't set.
	ProtectedPaths string
}

// prReviewCallers returns the jobs and steps under dir/.github/workflows that
// use SteerSpec/strspc-pr-review, as a reusable workflow or an action. The
// files are parsed, so a comment or a string that merely names the repository
// doesn't count. A file that can't be parsed is left out.
func prReviewCallers(dir string) []prReviewCaller {
	var out []prReviewCaller
	for _, f := range readWorkflowFiles(dir) {
		var wf struct {
			Jobs map[string]struct {
				Uses  string         `yaml:"uses"`
				With  map[string]any `yaml:"with"`
				Steps []struct {
					Uses string         `yaml:"uses"`
					With map[string]any `yaml:"with"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if yaml.Unmarshal(f.data, &wf) != nil {
			continue
		}
		for _, id := range sortedKeys(wf.Jobs) {
			job := wf.Jobs[id]
			if usesPRReview(job.Uses) {
				out = append(out, prReviewCaller{Path: f.path, ProtectedPaths: scalarString(job.With["protected-paths"])})
			}
			for _, step := range job.Steps {
				if usesPRReview(step.Uses) {
					out = append(out, prReviewCaller{Path: f.path, ProtectedPaths: scalarString(step.With["protected-paths"])})
				}
			}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// hasPRReviewCaller reports whether a workflow under dir/.github/workflows
// uses SteerSpec/strspc-pr-review. It decides whether ci init prints its hint.
func hasPRReviewCaller(dir string) bool {
	return len(prReviewCallers(dir)) > 0
}

// usesPRReview reports whether a uses: value names strspc-pr-review, at any
// ref and path: owner/repo[/path]@ref, compared without case as GitHub does.
func usesPRReview(uses string) bool {
	ref, _, _ := strings.Cut(strings.TrimSpace(uses), "@")
	parts := strings.SplitN(ref, "/", 3)
	return len(parts) >= 2 && strings.EqualFold(parts[0]+"/"+parts[1], prReviewRepo)
}

// protectedWorkflowsPath is what protected-paths must cover so that a pull
// request can't change the workflows that gate it (#416).
const protectedWorkflowsPath = ".github/workflows/**"

// coversWorkflows reports whether protected-paths, a comma-separated list of
// globs, covers every file of .github/workflows: a pattern of ** that
// .github/workflows/ starts with, such as .github/** or **.
func coversWorkflows(protected string) bool {
	for _, p := range strings.Split(protected, ",") {
		p = strings.TrimPrefix(strings.TrimSpace(p), "/")
		if p == "**" {
			return true
		}
		// The pattern's directory part is .github/workflows/ or one above it.
		if dirPart, ok := strings.CutSuffix(p, "**"); ok && strings.HasSuffix(dirPart, "/") && isDirPrefix(dirPart, workflowsDir+"/") {
			return true
		}
	}
	return false
}

// isDirPrefix reports whether dir, a directory path ending in a slash, is
// target or a directory above it.
func isDirPrefix(dir, target string) bool {
	return strings.HasPrefix(target, dir)
}

// setupStrspcUses matches a step's uses: of the setup-strspc action, at any
// ref. GitHub matches owner and repository names in any case.
var setupStrspcUses = regexp.MustCompile(`^\s*(?i:steerspec/strspc-cli)/\.github/actions/setup-strspc@\S+\s*$`)

// cliPin is a strspc version a workflow pins.
type cliPin struct {
	// Path is the workflow file, slash-separated.
	Path string
	// Input is the input that pins it: cli-version for a job calling one of
	// SteerSpec/.github's strspc workflows, version for a setup-strspc step.
	Input string
	// Version is the value as written, which may be latest or an expression.
	Version string
}

// cliPins returns the strspc versions the workflows under
// dir/.github/workflows pin, hand-written ones included, in file and job
// order. A file that can't be parsed is left out.
func cliPins(dir string) []cliPin {
	var out []cliPin
	for _, f := range readWorkflowFiles(dir) {
		var wf struct {
			Jobs map[string]struct {
				Uses  string         `yaml:"uses"`
				With  map[string]any `yaml:"with"`
				Steps []struct {
					Uses string         `yaml:"uses"`
					With map[string]any `yaml:"with"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if yaml.Unmarshal(f.data, &wf) != nil {
			continue
		}
		for _, id := range sortedKeys(wf.Jobs) {
			job := wf.Jobs[id]
			if m := reusableUses.FindStringSubmatch(job.Uses); m != nil {
				if _, ok := reusableKind[reusableFileName(m[1])]; ok {
					if v := scalarString(job.With["cli-version"]); v != "" {
						out = append(out, cliPin{Path: f.path, Input: "cli-version", Version: v})
					}
				}
			}
			for _, step := range job.Steps {
				if setupStrspcUses.MatchString(step.Uses) {
					if v := scalarString(step.With["version"]); v != "" {
						out = append(out, cliPin{Path: f.path, Input: "version", Version: v})
					}
				}
			}
		}
	}
	return out
}

// reusableFileName returns the name of a reusable workflow a uses: names, in
// lower case with the .yml extension ci init writes, for .yaml too.
func reusableFileName(file string) string {
	name := strings.ToLower(file)
	if base, ok := strings.CutSuffix(name, ".yaml"); ok {
		return base + ".yml"
	}
	return name
}
