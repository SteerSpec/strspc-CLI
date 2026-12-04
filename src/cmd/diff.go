package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/rulediff"
	"github.com/spf13/cobra"
)

func newDiffCmd() *cobra.Command {
	var (
		base       string
		prNumber   int
		jsonOutput bool
		strict     bool
		explain    bool
	)

	cmd := &cobra.Command{
		Use:   "diff <path>",
		Short: "Validate rule lifecycle transitions between git refs",
		Long: "Compare entity JSON files between a base git ref and the working tree, " +
			"enforcing lifecycle rules (Rule Manager Spec §7.2).\n\n" +
			"Accepts a single entity file or a directory of entity files. " +
			"Exit code 0 means all checks pass; 1 means violations were found.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			headPath := args[0]

			info, err := os.Stat(headPath)
			if err != nil {
				if os.IsNotExist(err) {
					return fmt.Errorf("path does not exist: %s", headPath)
				}
				return fmt.Errorf("accessing %s: %w", headPath, err)
			}

			// Resolve the git repo root from the given path so all git and gh
			// commands run from the correct repo, not the process working directory.
			repoDir, err := gitRoot(headPath)
			if err != nil {
				return err
			}

			// Resolve base ref: --pr takes precedence over --base.
			baseRef := base
			if prNumber > 0 {
				sha, err := prBaseSHA(prNumber, repoDir)
				if err != nil {
					return err
				}
				baseRef = sha
			}

			var res *result.Result
			if info.IsDir() {
				res, err = diffDir(headPath, baseRef, repoDir, strict)
			} else {
				res, err = diffFile(headPath, baseRef, repoDir, strict)
			}
			if err != nil {
				return err
			}

			w := cmd.OutOrStdout()

			if jsonOutput {
				if writeErr := writeJSON(w, res, explain); writeErr != nil {
					return writeErr
				}
				if !res.OK() {
					return fmt.Errorf("diff found %d error(s)", len(res.Errors()))
				}
				return nil
			}

			outputDiagnostics(w, res, explain)

			if !res.OK() {
				return fmt.Errorf("diff found %d error(s)", len(res.Errors()))
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "HEAD", "base git ref to compare against")
	cmd.Flags().IntVar(&prNumber, "pr", 0, "GitHub PR number (resolves base ref via gh CLI; requires gh)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output diagnostics as JSON")
	cmd.Flags().BoolVar(&strict, "strict", false, "treat warnings as errors")
	cmd.Flags().BoolVar(&explain, "explain", false, "explain what each diagnostic code means and how to fix it")

	return cmd
}

// diffFile compares a single entity file against its version at baseRef.
// If the file is absent at baseRef it is validated as a new entity.
func diffFile(headPath, baseRef, repoDir string, strict bool) (*result.Result, error) {
	headPath = filepath.Clean(headPath)
	rel, err := repoPath(headPath, repoDir)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", headPath, err)
	}
	if name := filepath.Base(headPath); isJSONName(name) && !strings.HasSuffix(name, ".json") {
		// The resolver's walk refuses it rather than skip it.
		return nil, fmt.Errorf("%s: a JSON file name must end in .json", headPath)
	}
	// A regular file only: a pipe or a device could block the read.
	if fi, err := os.Lstat(headPath); err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", headPath)
	}
	headData, err := os.ReadFile(headPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", headPath, err)
	}
	base, err := listBase(baseRef, rel, repoDir)
	if err != nil {
		return nil, fmt.Errorf("listing the base of %s: %w", headPath, err)
	}
	e, inBase := base[rel]
	switch {
	case inBase && e.kind == "commit":
		return nil, fmt.Errorf("%s at the base %w", rel, errDiffSubmodule)
	case inBase && e.mode != "100644" && e.mode != "100755":
		return nil, fmt.Errorf("%s at the base %w", rel, errDiffLink)
	}

	// RD023 checks against the base's list (CTRB-005): a change can't add
	// its own author, or drop the list, to let its new notes through.
	tree, err := writeBaseTree(base, baseRef, path.Dir(rel), repoDir)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", headPath, err)
	}
	defer tree.close()
	// One file alone can't show where its entity came from: in a Realm the
	// base doesn't know, it counts as moved unless the base holds nothing at
	// its path and it is diffed with the directory that holds the rest.
	contributors, err := tree.contributorsFor(rel, headPath, repoDir, func() (bool, error) { return true, nil })
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w (diff the directory holding the Realms to compare where its rules came from)", headPath, err)
	}
	opts := diffOpts(strict, contributors)

	var res *result.Result
	if inBase {
		baseData, err := readBlob(e.sha, repoDir)
		if err != nil {
			return nil, fmt.Errorf("reading %s at the base: %w", rel, err)
		}
		if bytes.Equal(baseData, headData) {
			return &result.Result{}, nil // file unchanged, like diffDir
		}
		res = rulediff.Compare(baseData, headData, opts...)
	} else {
		res = rulediff.CompareNew(headData, opts...)
	}

	// Attach file path context to each diagnostic (matching lintDirPerFile pattern).
	for i := range res.Diagnostics {
		if res.Diagnostics[i].Path == "" {
			res.Diagnostics[i].Path = headPath
		} else {
			res.Diagnostics[i].Path = headPath + ": " + res.Diagnostics[i].Path
		}
	}
	return res, nil
}

// diffDir compares the entity files in the tree of headDir against their
// versions at baseRef, and the Realms of the two trees (rulediff.CompareRealms).
// The entity files are those the resolver reads: every .json file but
// realm.json, outside _schema directories. The base is read at headDir as
// given, and a link on the way, a linked entity file or directory, or a
// submodule is refused: diff couldn't compare what they hold. Only files whose
// content differs from the base (or are new) are validated, and files deleted
// from headDir are reported as RD005 unless they held no entity.
func diffDir(headDir, baseRef, repoDir string, strict bool) (*result.Result, error) {
	headDir = filepath.Clean(headDir)
	relDir, err := repoPath(headDir, repoDir)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", headDir, err)
	}
	base, err := listBase(baseRef, relDir, repoDir)
	if err != nil {
		return nil, fmt.Errorf("listing the base of %s: %w", headDir, err)
	}
	baseFiles, err := baseEntityFiles(base)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", headDir, err)
	}

	// RD023 checks against the base's lists (CTRB-005): a change can't add
	// its own author, or drop a list, to let its new notes through.
	tree, err := writeBaseTree(base, baseRef, relDir, repoDir)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", headDir, err)
	}
	defer tree.close()

	res := &result.Result{}
	// The contributors of each file's Realm at the base, by directory: a walk
	// from a parent Realm reaches its sub-realms, and one from above reaches
	// several Realms.
	// The base's entity IDs, read once if a file lands in a Realm the base
	// doesn't know: one whose entity the base held was moved there.
	var baseIDs map[string]bool
	heldByBase := func(full string, headData []byte) (bool, error) {
		if _, ok := baseFiles[full]; ok {
			return true, nil
		}
		if baseIDs == nil {
			baseIDs = map[string]bool{}
			for _, e := range baseFiles {
				data, err := readBlob(e.sha, repoDir)
				if err != nil {
					return false, fmt.Errorf("reading the base: %w", err)
				}
				if ef, err := entity.Parse(data); err == nil {
					baseIDs[ef.Entity.ID] = true
				}
			}
		}
		ef, err := entity.Parse(headData)
		return err == nil && baseIDs[ef.Entity.ID], nil
	}
	contributorsOf := func(full, headPath string, headData []byte) ([]entity.Contributor, error) {
		list, err := tree.contributorsFor(full, headPath, repoDir, func() (bool, error) { return heldByBase(full, headData) })
		if err != nil {
			return nil, fmt.Errorf("diff %s: %w", full, err)
		}
		return list, nil
	}

	headFiles := map[string]bool{}
	walkErr := filepath.WalkDir(headDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == headDir {
			return nil
		}
		if d.Name() == ".git" {
			if relDir == "." && filepath.Dir(p) == headDir {
				// The repository's own: a directory, or a file in a linked
				// worktree, where SkipDir would skip the rest of the root.
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			return fmt.Errorf("%s %w", filepath.Dir(p), errDiffSubmodule)
		}
		if isLinkOrJunction(p, d.Type()) {
			if err := checkHeadLink(p); err != nil {
				return err
			}
			if d.IsDir() {
				return filepath.SkipDir // never followed
			}
			return nil
		}
		if d.IsDir() {
			if d.Name() == "_schema" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() && isJSONName(d.Name()) {
			return fmt.Errorf("%s is not a regular file", p)
		}
		if isJSONName(d.Name()) && !strings.HasSuffix(d.Name(), ".json") {
			// The resolver's walk refuses it rather than skip it.
			return fmt.Errorf("%s: a JSON file name must end in .json", p)
		}
		if !isEntityFileName(d.Name()) {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}

		rel, relErr := filepath.Rel(headDir, p)
		if relErr != nil {
			return relErr
		}
		full := joinRepo(relDir, filepath.ToSlash(rel))
		headFiles[full] = true

		headData, readErr := os.ReadFile(p)
		if readErr != nil {
			return fmt.Errorf("reading %s: %w", p, readErr)
		}
		e, inBase := baseFiles[full]
		var baseData []byte
		if inBase {
			if baseData, err = readBlob(e.sha, repoDir); err != nil {
				return fmt.Errorf("reading %s at the base: %w", full, err)
			}
			if bytes.Equal(baseData, headData) {
				return nil // file unchanged — nothing to validate
			}
		}
		list, listErr := contributorsOf(full, p, headData)
		if listErr != nil {
			return listErr
		}
		opts := diffOpts(strict, list)
		var diags []result.Diagnostic
		if inBase {
			diags = rulediff.Compare(baseData, headData, opts...).Diagnostics
		} else {
			diags = rulediff.CompareNew(headData, opts...).Diagnostics
		}
		for _, diag := range diags {
			if diag.Path == "" {
				diag.Path = p
			} else {
				diag.Path = p + ": " + diag.Path
			}
			res.Add(diag)
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walking %s: %w", headDir, walkErr)
	}

	// Report files deleted from headDir: in the base but absent from the walk.
	for _, full := range slices.Sorted(maps.Keys(baseFiles)) {
		if headFiles[full] {
			continue
		}
		data, err := readBlob(baseFiles[full].sha, repoDir)
		if err != nil {
			return nil, fmt.Errorf("reading %s at the base: %w", full, err)
		}
		if rulediff.DeletionAllowed(data) {
			continue // it held no entity
		}
		rel := strings.TrimPrefix(full, relDir+"/")
		if relDir == "." {
			rel = full
		}
		res.Add(result.Diagnostic{
			Module:   "rule-diff",
			Code:     "RD005",
			Severity: result.Error,
			Message:  "entity file deleted: " + rel,
			Path:     filepath.Join(headDir, filepath.FromSlash(rel)),
		})
	}

	if len(headFiles) == 0 && len(baseFiles) == 0 {
		res.Add(result.Diagnostic{
			Module:   "rule-diff",
			Code:     "RD000",
			Severity: result.Error,
			Message:  fmt.Sprintf("no entity JSON files found in %s", headDir),
			Path:     headDir,
		})
	}

	realms, err := compareBaseRealms(tree, relDir, headDir, strict)
	if err != nil {
		return nil, err
	}
	for _, d := range realms.Diagnostics {
		res.Add(d)
	}
	return res, nil
}

// gitRoot returns the root of the git repository that contains p.
func gitRoot(p string) (string, error) {
	dir := p
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		dir = filepath.Dir(p)
	}
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s (git error: %w, output: %s)",
			p, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// realAbs returns the absolute real path of p, resolving symlinks on the parent
// directory. This handles files that may not yet exist in the working tree.
func realAbs(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return abs, nil // fall back to non-symlink-resolved path
	}
	return filepath.Join(dir, filepath.Base(abs)), nil
}

// prBaseSHA returns the base commit SHA for a GitHub PR using the gh CLI.
// repoDir is used as the working directory so gh infers the correct repository.
func prBaseSHA(prNum int, repoDir string) (string, error) {
	cmd := exec.Command("gh", "pr", "view", strconv.Itoa(prNum),
		"--json", "baseRefOid", "--jq", ".baseRefOid")
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return "", fmt.Errorf("resolving PR #%d base SHA (requires gh CLI): %s", prNum, msg)
		}
		return "", fmt.Errorf("resolving PR #%d base SHA (requires gh CLI): %w", prNum, err)
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return "", fmt.Errorf("gh returned empty base SHA for PR #%d", prNum)
	}
	return sha, nil
}

// diffOpts builds the rulediff option slice from CLI flags and the
// contributors of the Realm holding the file, for RD023.
func diffOpts(strict bool, contributors []entity.Contributor) []rulediff.Option {
	opts := []rulediff.Option{rulediff.WithContributors(contributors)}
	if strict {
		opts = append(opts, rulediff.WithStrict(true))
	}
	return opts
}

// isExitError reports whether err is or wraps an *exec.ExitError and sets
// target if so.
func isExitError(err error, target **exec.ExitError) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	if target != nil {
		*target = exitErr
	}
	return true
}
