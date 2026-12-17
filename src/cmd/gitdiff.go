package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// diffSourceKind names where `strspc check` takes its diff from.
type diffSourceKind string

// Diff sources in precedence order (highest first).
const (
	diffFromFile       diffSourceKind = "file"        // --diff-file
	diffFromStaged     diffSourceKind = "staged"      // --staged: index vs HEAD
	diffFromPR         diffSourceKind = "pr"          // --pr: merge-base of the PR base vs working tree
	diffFromBase       diffSourceKind = "base"        // --base: merge-base of a ref vs working tree
	diffFromGitHubBase diffSourceKind = "github-base" // $GITHUB_BASE_REF (origin/<ref>, fetched if missing)
	diffFromHead       diffSourceKind = "head"        // working tree vs HEAD

	// diffFromTree is used by `strspc rule verify` only: not a diff but the
	// tracked files of the working tree, audited as they stand.
	diffFromTree diffSourceKind = "tree"
)

// diffFlags are the diff-selection flags of `strspc check`.
type diffFlags struct {
	DiffFile string
	Staged   bool
	PR       int
	Base     string
}

// diffSource is a resolved diff selection.
type diffSource struct {
	Kind diffSourceKind
	Ref  string // file path, git ref, remote branch name, or PR number
}

// String describes the selection for humans (verbose output, JSON).
func (s diffSource) String() string {
	switch s.Kind {
	case diffFromFile:
		return "diff file " + s.Ref
	case diffFromStaged:
		return "staged changes (index vs HEAD)"
	case diffFromPR:
		return "PR #" + s.Ref + " base vs working tree"
	case diffFromBase:
		return "base " + s.Ref + " vs working tree"
	case diffFromGitHubBase:
		return "GITHUB_BASE_REF origin/" + s.Ref + " vs working tree"
	case diffFromTree:
		if s.Ref != "" {
			return s.Ref // a full description, from treeScope
		}
		return "all tracked files"
	default:
		return "working tree vs HEAD"
	}
}

// resolveDiffSource applies the precedence
// diff-file > staged > pr > base > $GITHUB_BASE_REF > HEAD.
// getenv is injected so the chain is testable without touching the process
// environment.
func resolveDiffSource(f diffFlags, getenv func(string) string) diffSource {
	switch {
	case f.DiffFile != "":
		return diffSource{Kind: diffFromFile, Ref: f.DiffFile}
	case f.Staged:
		return diffSource{Kind: diffFromStaged}
	case f.PR > 0:
		return diffSource{Kind: diffFromPR, Ref: strconv.Itoa(f.PR)}
	case f.Base != "":
		return diffSource{Kind: diffFromBase, Ref: f.Base}
	}
	if ref := strings.TrimSpace(getenv("GITHUB_BASE_REF")); ref != "" {
		return diffSource{Kind: diffFromGitHubBase, Ref: ref}
	}
	return diffSource{Kind: diffFromHead}
}

// resolvePRBase returns the base commit SHA of a GitHub PR. Package-level so
// tests can stub the gh CLI.
var resolvePRBase = prBaseSHA

// diffExcludes are paths that are never evaluated. A source of scope global
// governs every file of the project (SPCFGSRC-004), its rule files under
// rules/ and the Configuration included, so those are evaluated; an edited
// rule also goes with the diff as context (ruleeval.WithRuleFiles). What is
// excluded is tool state, not project content, and can be stale evidence:
// what the CLI writes under .strspc/, the records of earlier verdicts
// (verifiedDir) and the evaluation cache (evalCacheFiles), and the beads
// tracker's export, .beads/issues.jsonl (an open issue read as evidence that
// a rule isn't met). Every other file under .strspc/ and .beads/, such as
// .strspc/.gitignore or the git hooks beads installs, is evaluated. A
// directory matches everything beneath it.
var diffExcludes = toolStatePaths()

// toolStatePaths returns the paths diffExcludes holds.
func toolStatePaths() []string {
	out := []string{verifiedDir}
	for _, name := range evalCacheFiles {
		out = append(out, path.Join(".strspc", name))
	}
	return append(out, ".beads/issues.jsonl")
}

// collectDiff produces the unified diff for src. Git commands run from
// repoDir so that paths in the diff are repository-relative; subDir (also
// repository-relative, "." for the root) restricts the diff to the checked
// project. The returned diff is empty (not an error) when nothing changed.
func collectDiff(ctx context.Context, repoDir, subDir string, src diffSource) (string, error) {
	switch src.Kind {
	case diffFromFile:
		data, err := os.ReadFile(src.Ref)
		if err != nil {
			return "", fmt.Errorf("reading diff file: %w", err)
		}
		return filterDiff(string(data), subDir), nil

	case diffFromStaged:
		return runGitDiff(ctx, repoDir, subDir, "--cached")

	case diffFromPR:
		pr, err := strconv.Atoi(src.Ref)
		if err != nil {
			return "", fmt.Errorf("invalid PR number %q", src.Ref)
		}
		sha, err := resolvePRBase(pr, repoDir)
		if err != nil {
			return "", err
		}
		return diffAgainstBase(ctx, repoDir, subDir, sha)

	case diffFromBase:
		return diffAgainstBase(ctx, repoDir, subDir, src.Ref)

	case diffFromGitHubBase:
		ref, err := ensureRemoteBranch(ctx, repoDir, src.Ref)
		if err != nil {
			return "", err
		}
		return diffAgainstBase(ctx, repoDir, subDir, ref)

	default:
		return runGitDiff(ctx, repoDir, subDir, "HEAD")
	}
}

// diffAgainstBase diffs the working tree against the merge base of base and
// HEAD, so that commits that landed on the base branch after the branch
// point never show up as changes. When no merge base exists (shallow clone,
// unrelated histories) base itself is used.
func diffAgainstBase(ctx context.Context, repoDir, subDir, base string) (string, error) {
	if _, err := git(ctx, repoDir, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return "", fmt.Errorf("invalid base ref %q: %w", base, err)
	}
	from := base
	if mb, err := git(ctx, repoDir, "merge-base", base, "HEAD"); err == nil && strings.TrimSpace(mb) != "" {
		from = strings.TrimSpace(mb)
	}
	return runGitDiff(ctx, repoDir, subDir, from)
}

// ensureRemoteBranch returns origin/<branch>, fetching it first when the
// remote-tracking ref is absent (CI checkouts often fetch a single ref).
func ensureRemoteBranch(ctx context.Context, repoDir, branch string) (string, error) {
	ref := "origin/" + branch
	if _, err := git(ctx, repoDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
		return ref, nil
	}
	refspec := "+refs/heads/" + branch + ":refs/remotes/origin/" + branch
	if _, err := git(ctx, repoDir, "fetch", "--no-tags", "origin", refspec); err != nil {
		return "", fmt.Errorf("fetching GITHUB_BASE_REF %q from origin: %w", branch, err)
	}
	return ref, nil
}

// gitDiffArgs builds the argument list for the diff command: unified
// context of 3, no colour or external drivers, only added, copied, modified
// and renamed files, restricted to subDir minus the excludes. Pathspecs are
// literal so that a project directory such as `svc[1]` is neither read as a
// glob nor confused with a sibling `svc1`. The a/ and b/ prefixes are set
// whatever diff.mnemonicPrefix or diff.noprefix say: the evaluator reads the
// paths of the diff in that form, to tell which local source's directory it
// touches (SPCFGSRC-005). --no-textconv diffs a file's text, never what a
// textconv driver makes of it; runGitDiff makes the repository's attributes
// not apply.
func gitDiffArgs(subDir string, rangeArgs ...string) []string {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "-U3", "--diff-filter=ACMR"}
	args = append(args, rangeArgs...)
	if subDir == "" {
		subDir = "."
	}
	if subDir == "." {
		args = append(args, "--", ".")
	} else {
		args = append(args, "--", ":(literal)"+filepath.ToSlash(subDir))
	}
	return append(args, diffExcludeSpecs(subDir)...)
}

// diffExcludeSpecs returns the exclude pathspecs for diffExcludes, rooted
// at subDir ("." for the repository root). git leaves an excluded path out
// before it detects renames, so a file moved out of an excluded directory
// shows as added, with its content.
func diffExcludeSpecs(subDir string) []string {
	specs := make([]string, 0, len(diffExcludes))
	for _, ex := range diffExcludes {
		p := ex
		if subDir != "." && subDir != "" {
			p = path.Join(filepath.ToSlash(subDir), ex)
		}
		specs = append(specs, ":(exclude,literal)"+p)
	}
	return specs
}

// treePathspecs turns `rule verify --path` and `--exclude` values, relative
// to the project directory subDir, into repository-relative glob pathspecs.
// A value that is absolute or climbs out of the project is refused. No
// --path means the whole project; excludes are subtracted from it.
func treePathspecs(subDir string, paths, excludes []string) ([]string, error) {
	if subDir == "" {
		subDir = "."
	}
	var specs []string
	if len(paths) == 0 {
		if subDir == "." {
			specs = []string{"."}
		} else {
			specs = []string{":(literal)" + filepath.ToSlash(subDir)}
		}
	} else {
		for _, p := range paths {
			g, ok, err := projectGlob("--path", subDir, p)
			if err != nil {
				return nil, err
			}
			if ok {
				specs = append(specs, ":(glob)"+g)
			}
		}
		if len(specs) == 0 {
			return nil, errors.New("--path values are empty")
		}
	}
	for _, p := range excludes {
		g, ok, err := projectGlob("--exclude", subDir, p)
		if err != nil {
			return nil, err
		}
		if ok {
			specs = append(specs, ":(exclude,glob)"+g)
		}
	}
	return specs, nil
}

// projectGlob cleans one --path or --exclude value and roots it at subDir.
// The project prefix is escaped so that a directory such as `svc[1]` is
// matched literally and a glob cannot reach a sibling such as `svc1`; only
// the user's value is a pattern. ok is false for a blank value, which is
// skipped.
func projectGlob(flag, subDir, p string) (glob string, ok bool, err error) {
	p = filepath.ToSlash(strings.TrimSpace(p))
	if p == "" {
		return "", false, nil
	}
	clean := path.Clean(p)
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false, fmt.Errorf("%s %q must be relative to the project and stay inside it", flag, p)
	}
	if subDir == "." || subDir == "" {
		return clean, true, nil
	}
	return escapeGlob(filepath.ToSlash(subDir)) + "/" + clean, true, nil
}

// escapeGlob makes the characters git's glob pathspec magic treats as
// pattern syntax literal by wrapping each in a one-character class (`[` →
// `[[]`, `]` → `[]]`, `*` → `[*]`, `?` → `[?]`). A backslash escape would
// do on Unix, but Git for Windows turns backslashes in a pathspec into path
// separators. A backslash, which only Unix allows in a name, is escaped
// inside its class.
func escapeGlob(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch c {
		case '*', '?', '[', ']':
			b.WriteByte('[')
			b.WriteRune(c)
			b.WriteByte(']')
		case '\\':
			b.WriteString(`[\\]`)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// filterDiff applies to a file-backed diff the restrictions git enforces for
// the generated ones: sections touching the excluded paths are dropped, and
// when the project is a sub-directory of the repository, sections outside it
// are dropped too. Paths are read from the `diff --git a/X b/Y` header (the
// b/ side, quoted when git had to escape it); a section whose header cannot
// be parsed is kept so that nothing is silently lost. Sections stay intact.
func filterDiff(diff, subDir string) string {
	if subDir == "" {
		subDir = "."
	}
	sections := splitDiffSections(diff)
	if len(sections) == 0 {
		return diff
	}
	var b strings.Builder
	for _, sec := range sections {
		if isDeletionSection(sec) {
			continue // git-generated diffs use --diff-filter=ACMR: deletions are never evaluated
		}
		p, ok := diffHeaderPath(sec)
		if ok && excludedFromDiff(p, subDir) {
			continue
		}
		if !ok && moveTouchesExclude(sec, subDir) {
			continue
		}
		b.WriteString(sec)
	}
	return b.String()
}

// isDeletionSection reports whether a section removes a file: it carries a
// `deleted file mode` header or its post-image is /dev/null. Only the header
// lines before the first hunk are inspected.
func isDeletionSection(section string) bool {
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "@@") {
			return false
		}
		if strings.HasPrefix(line, "deleted file mode ") || strings.TrimSpace(line) == "+++ /dev/null" {
			return true
		}
	}
	return false
}

// moveTouchesExclude reports whether a section with no `+++` line, such as
// a pure rename or copy, moves a file to an excluded path: its `rename to` or
// `copy to` header names one. Its `diff --git a/X b/Y` header names two
// paths, so diffHeaderPath can't read it. A move out of an excluded path is
// kept: the file it leaves is part of the project, as git shows it when the
// source is left out by a pathspec.
func moveTouchesExclude(section, subDir string) bool {
	_, rest, _ := strings.Cut(section, "\n")
	for _, line := range strings.Split(rest, "\n") {
		if strings.HasPrefix(line, "@@") {
			return false
		}
		for _, prefix := range []string{"rename to ", "copy to "} {
			v, ok := strings.CutPrefix(line, prefix)
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			if strings.HasPrefix(v, "\"") {
				unq, err := strconv.Unquote(v)
				if err != nil {
					return true // unreadable path: don't risk showing an excluded file
				}
				v = unq
			}
			if excludedFromDiff(path.Clean(filepath.ToSlash(v)), subDir) {
				return true
			}
		}
	}
	return false
}

// splitDiffSections splits a unified diff at every `diff --git ` line. Text
// before the first header forms a section of its own (and is always kept).
func splitDiffSections(diff string) []string {
	var sections []string
	start := 0
	for i := 0; i < len(diff); {
		next := strings.Index(diff[i:], "\ndiff --git ")
		if next < 0 {
			break
		}
		cut := i + next + 1
		sections = append(sections, diff[start:cut])
		start = cut
		i = cut + len("diff --git ")
	}
	if start < len(diff) {
		sections = append(sections, diff[start:])
	}
	return sections
}

// diffHeaderPath extracts the post-image path of a section. The `+++ b/P`
// line is authoritative when present (new and modified files). Otherwise the
// `diff --git a/P b/P` header is accepted only when both sides are the same
// path, split at the midpoint, so a file name containing " b/" cannot steer
// the parse. Quoted paths (git escapes control and non-ASCII characters) are
// unquoted. Anything ambiguous reports false and the section is kept.
func diffHeaderPath(section string) (string, bool) {
	header, rest, _ := strings.Cut(section, "\n")
	for _, line := range strings.Split(rest, "\n") {
		if strings.HasPrefix(line, "@@") {
			break // hunks start: no more headers
		}
		target, ok := strings.CutPrefix(line, "+++ ")
		if !ok {
			continue
		}
		if p, ok := stripBSide(strings.TrimSpace(target)); ok {
			return p, true
		}
		return "", false // +++ /dev/null or an unexpected form
	}
	hdr, ok := strings.CutPrefix(header, "diff --git ")
	if !ok {
		return "", false
	}
	hdr = strings.TrimSpace(hdr)
	if strings.HasPrefix(hdr, "\"") || strings.HasSuffix(hdr, "\"") {
		// `"a/P" "b/P"`: both sides quoted and identical.
		mid := strings.Index(hdr, "\" \"")
		if mid < 0 {
			return "", false
		}
		a, errA := strconv.Unquote(hdr[:mid+1])
		b, errB := strconv.Unquote(hdr[mid+2:])
		if errA != nil || errB != nil || strings.TrimPrefix(a, "a/") != strings.TrimPrefix(b, "b/") {
			return "", false
		}
		return stripBSide(b)
	}
	// `a/P b/P`: len = 2*len(P) + 5, and the two halves must agree.
	if (len(hdr)-5)%2 != 0 {
		return "", false
	}
	n := (len(hdr) - 5) / 2
	a, b := hdr[:n+2], hdr[n+3:]
	if hdr[n+2] != ' ' || !strings.HasPrefix(a, "a/") || !strings.HasPrefix(b, "b/") || a[2:] != b[2:] {
		return "", false
	}
	return stripBSide(b)
}

// stripBSide turns `b/P` or `"b/P"` into the cleaned slash path P.
func stripBSide(target string) (string, bool) {
	if strings.HasPrefix(target, "\"") {
		unq, err := strconv.Unquote(target)
		if err != nil {
			return "", false
		}
		target = unq
	}
	p, ok := strings.CutPrefix(target, "b/")
	if !ok || p == "" {
		return "", false
	}
	return path.Clean(filepath.ToSlash(p)), true
}

// excludedFromDiff reports whether a repository-relative path must not be
// evaluated: it lies outside subDir (paths in a diff file are expected to be
// repository-relative, as `git diff` prints them from the root), or under one
// of diffExcludes, matched both relative to subDir and bare so that a diff
// generated from the project directory itself is filtered too.
func excludedFromDiff(p, subDir string) bool {
	if subDir != "." && !strings.HasPrefix(p, subDir+"/") {
		return true
	}
	return underAnyExclude(p, subDir)
}

// underAnyExclude reports whether p is one of diffExcludes, or lies under
// one, rooted at subDir (or at the repository root when subDir is ".").
func underAnyExclude(p, subDir string) bool {
	for _, ex := range diffExcludes {
		if subDir != "." && matchesExclude(p, path.Join(subDir, ex)) {
			return true
		}
		if matchesExclude(p, ex) {
			return true
		}
	}
	return false
}

// matchesExclude reports whether p is ex itself (a file exclude) or lies
// beneath it (a directory exclude), as a literal pathspec matches.
func matchesExclude(p, ex string) bool {
	return p == ex || strings.HasPrefix(p, ex+"/")
}

// emptyTreeID is the ID of git's empty tree, which every repository knows.
const emptyTreeID = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// gitAttrSourceSupported reports whether git takes --attr-source (2.40 and
// later). Package-level so tests can take the other path.
var gitAttrSourceSupported = sync.OnceValue(func() bool {
	out, err := exec.Command("git", "version").Output()
	return err == nil && gitVersionAtLeast(string(out), 2, 40)
})

// gitVersionAtLeast reports whether `git version` output names a release at
// least major.minor.
func gitVersionAtLeast(out string, major, minor int) bool {
	f := strings.Fields(out)
	if len(f) < 3 {
		return false
	}
	parts := strings.SplitN(f[2], ".", 3)
	if len(parts) < 2 {
		return false
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return ma > major || (ma == major && mi >= minor)
}

// runGitDiff diffs every text file as text, whatever .gitattributes says:
// an attribute such as `-diff`, `binary` or `diff=<driver>` would otherwise
// make a source file's change "Binary files … differ", with no line for the
// evaluator. The attributes are read from the empty tree (--attr-source), so
// none of the repository's applies, and git's own detection still reports a
// file holding a NUL byte as binary. A git older than 2.40 has no
// --attr-source: --text diffs every file as text, and a section holding a
// NUL byte is reported as binary here instead (binarySectionsAsBinary).
func runGitDiff(ctx context.Context, repoDir, subDir string, rangeArgs ...string) (string, error) {
	args := gitDiffArgs(subDir, rangeArgs...)
	attrSource := gitAttrSourceSupported()
	if attrSource {
		args = append([]string{"--attr-source=" + emptyTreeID}, args...)
	} else {
		args = append([]string{args[0], "--text"}, args[1:]...)
	}
	out, err := git(ctx, repoDir, args...)
	if err != nil {
		return "", fmt.Errorf("collecting diff: %w", err)
	}
	if !attrSource {
		out = binarySectionsAsBinary(out)
	}
	return out, nil
}

// binarySectionsAsBinary replaces each section of diff holding a NUL byte,
// a binary file git diffed as text (--text), by its header lines and the
// line git writes for a binary file, so its bytes never reach the
// evaluator.
func binarySectionsAsBinary(diff string) string {
	if !strings.Contains(diff, "\x00") {
		return diff
	}
	var b strings.Builder
	for _, sec := range splitDiffSections(diff) {
		if !strings.Contains(sec, "\x00") {
			b.WriteString(sec)
			continue
		}
		for _, line := range strings.SplitAfter(sec, "\n") {
			if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "@@") {
				break
			}
			b.WriteString(line)
		}
		b.WriteString("Binary files differ\n")
	}
	return b.String()
}

// git runs a git command in repoDir and returns its stdout. Failures carry
// git's stderr so the user sees the real cause (unknown ref, no commits…).
func git(ctx context.Context, repoDir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// Named by its subcommand, after any global option.
		sub := args[0]
		for _, a := range args {
			if !strings.HasPrefix(a, "-") {
				sub = a
				break
			}
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("git %s: %s", sub, msg)
		}
		return "", fmt.Errorf("git %s: %w", sub, err)
	}
	return string(out), nil
}

// repoRelativeFile returns the file at p relative to repoDir with forward
// slashes, as git names it: links are resolved on repoDir and on p's parent
// directory, so that they compare, but not on the file itself, which a diff
// names by its own path even when it is a link. It fails when p is not inside
// repoDir.
func repoRelativeFile(repoDir, p string) (string, error) {
	realRepo, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		realRepo = repoDir
	}
	realFile, err := realAbs(p)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", p, err)
	}
	rel, err := filepath.Rel(realRepo, realFile)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", p, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is not a file inside %s", p, repoDir)
	}
	return filepath.ToSlash(rel), nil
}

// repoRelative returns dir relative to repoDir with forward slashes ("."
// when they are the same directory), resolving symlinks on both sides.
func repoRelative(repoDir, dir string) (string, error) {
	realRepo, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		realRepo = repoDir
	}
	realDir, err := realAbs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(realDir); err == nil {
		realDir = resolved
	}
	rel, err := filepath.Rel(realRepo, realDir)
	if err != nil {
		return "", err
	}
	if rel == "." || rel == "" {
		return ".", nil
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside the git repository %s", dir, repoDir)
	}
	return filepath.ToSlash(rel), nil
}
