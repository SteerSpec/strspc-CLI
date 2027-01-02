package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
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
// Its hunks show each NUL byte and each byte that isn't UTF-8 visibly
// (visibleHunks), once the paths have been filtered and the binary test has
// seen the original bytes.
func collectDiff(ctx context.Context, repoDir, subDir string, src diffSource) (string, error) {
	diff, err := rawDiff(ctx, repoDir, subDir, src)
	if err != nil {
		return "", fmt.Errorf("%s: %w", src.chosenBy(), err)
	}
	return visibleHunks(diff), nil
}

// chosenBy names what selected s, the flag or variable a user would look at
// when its diff can't be had, for the start of an error message.
func (s diffSource) chosenBy() string {
	switch s.Kind {
	case diffFromFile:
		return "--diff-file"
	case diffFromStaged:
		return "--staged"
	case diffFromPR:
		return "--pr"
	case diffFromBase:
		return "--base"
	case diffFromGitHubBase:
		return "GITHUB_BASE_REF"
	default:
		return "diff against HEAD"
	}
}

// rawDiff is collectDiff before visibleHunks.
func rawDiff(ctx context.Context, repoDir, subDir string, src diffSource) (string, error) {
	switch src.Kind {
	case diffFromFile:
		data, err := os.ReadFile(src.Ref)
		if err != nil {
			return "", fmt.Errorf("reading the file: %w", err)
		}
		return filterDiff(string(data), subDir), nil

	case diffFromStaged:
		return runGitDiff(ctx, repoDir, subDir, true, "--cached")

	case diffFromPR:
		pr, err := strconv.Atoi(src.Ref)
		if err != nil {
			return "", fmt.Errorf("%q is not a number", src.Ref)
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
		return runGitDiff(ctx, repoDir, subDir, false, "HEAD")
	}
}

// diffAgainstBase diffs the working tree against the merge base of base and
// HEAD, so that commits that landed on the base branch after the branch
// point never show up as changes. When no merge base exists (shallow clone,
// unrelated histories) base itself is used.
func diffAgainstBase(ctx context.Context, repoDir, subDir, base string) (string, error) {
	if _, err := git(ctx, repoDir, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return "", fmt.Errorf("%q is not a commit: %w", base, err)
	}
	from := base
	if mb, err := git(ctx, repoDir, "merge-base", base, "HEAD"); err == nil && strings.TrimSpace(mb) != "" {
		from = strings.TrimSpace(mb)
	}
	return runGitDiff(ctx, repoDir, subDir, false, from)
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
		return "", fmt.Errorf("fetching %q from origin: %w", branch, err)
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
// touches (SPCFGSRC-005). --text diffs every file as text, whatever its
// `diff` attribute says, and --no-textconv diffs a file's own text, never
// what a textconv driver makes of it; runGitDiff reports a section as binary
// only where git itself would (binarySectionsAsBinary).
func gitDiffArgs(subDir string, rangeArgs ...string) []string {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--text", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "-U3", "--diff-filter=ACMR"}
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

// runGitDiff diffs every text file as text, whatever .gitattributes says:
// an attribute such as `-diff`, `binary` or `diff=<driver>` would otherwise
// make a source file's change "Binary files … differ", with no line for the
// evaluator. gitDiffArgs passes --text, which overrides those for the output,
// and --no-textconv; the repository's attributes still drive the working
// tree's conversions (`text`, `eol`, `filter`), so a checked-out file
// compares with its blob as git normally compares it. staged says the diff
// is index vs HEAD (--cached); otherwise its post-image is the working tree.
// binarySectionsAsBinary reports as "Binary files differ" only a section
// that git, attributes aside, would also call binary.
func runGitDiff(ctx context.Context, repoDir, subDir string, staged bool, rangeArgs ...string) (string, error) {
	out, err := git(ctx, repoDir, gitDiffArgs(subDir, rangeArgs...)...)
	if err != nil {
		return "", fmt.Errorf("collecting diff: %w", err)
	}
	return binarySectionsAsBinary(out, diffSides{ctx: ctx, repoDir: repoDir, staged: staged}), nil
}

// gitBinaryProbe is how many leading bytes of a file git searches for a NUL
// byte before it calls the file binary (buffer_is_binary in git's
// xdiff-interface.c).
const gitBinaryProbe = 8000

// binarySectionsAsBinary replaces a section of diff, a --text diff, by its
// header lines and "Binary files differ", the line git writes for a binary
// file, when both hold:
//
//   - git calls the file binary: the first 8000 bytes of its pre-image or of
//     its post-image hold a NUL byte (diffSides.gitCallsBinary), and
//   - a line of its hunks is not valid UTF-8.
//
// Any other section stays text, so a text file whose NUL byte git doesn't
// see, or one that is valid UTF-8, keeps its changed lines; collectDiff
// then writes its NUL bytes as \0 (visibleHunks). Nothing git shows as
// text without --text is reported as binary. The sides are read only for a
// section that holds a NUL byte and a line that isn't valid UTF-8.
func binarySectionsAsBinary(diff string, sides diffSides) string {
	if !strings.Contains(diff, "\x00") {
		return diff
	}
	var b strings.Builder
	for _, sec := range splitDiffSections(diff) {
		switch {
		case !strings.Contains(sec, "\x00"):
			b.WriteString(sec)
		case !reportedBinary(hunksAreUTF8(sec), func() bool { return sides.gitCallsBinary(sec) }):
			b.WriteString(sec)
		default:
			for _, line := range strings.SplitAfter(sec, "\n") {
				if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "@@") {
					break
				}
				b.WriteString(line)
			}
			b.WriteString("Binary files differ\n")
		}
	}
	return b.String()
}

// hunksAreUTF8 reports whether every line of section's hunks is valid UTF-8
// (a NUL byte is). The header lines and the `@@` lines, which hold paths and
// a function heading git may cut short, are not looked at.
func hunksAreUTF8(section string) bool {
	inHunks := false
	for _, line := range strings.Split(section, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunks = true
		case inHunks && !utf8.ValidString(line):
			return false
		}
	}
	return true
}

// diffSides reads the two sides of a section of a generated diff, to apply
// git's own binary test to them. The pre-image is always a blob; the
// post-image is a blob of the index when staged, otherwise the working tree
// file.
type diffSides struct {
	ctx     context.Context
	repoDir string
	staged  bool
}

// gitCallsBinary reports whether git would call the file of section binary:
// a NUL byte in the first gitBinaryProbe bytes of its pre-image or of its
// post-image. Each side is read by the object ID of the section's `index`
// line, so a renamed file or a quoted path needs no path; an all-zero ID is
// an absent side (an added file). When the post-image of a working-tree diff
// is not in the object store, it is read from the working tree file, the
// path of the `+++` line, inside repoDir and never through a symbolic link.
// A side that can't be read counts as holding no NUL byte, so the section
// stays text.
func (s diffSides) gitCallsBinary(section string) bool {
	oldID, newID, ok := sectionObjectIDs(section)
	if !ok {
		return false
	}
	if data, err := s.blobHead(oldID); err == nil && gitCallsContentBinary(data) {
		return true
	}
	data, err := s.blobHead(newID)
	if err == nil || s.staged {
		return err == nil && gitCallsContentBinary(data)
	}
	p, ok := diffHeaderPath(section)
	if !ok {
		return false
	}
	data, err = worktreeHead(s.repoDir, p, gitBinaryProbe)
	return err == nil && gitCallsContentBinary(data)
}

// reportedBinary is the rule check and rule verify share: a file, or a
// section of a diff, is reported as binary, its content left out, only when
// its text is not valid UTF-8 and git calls it binary. gitBinary is called
// only for text that isn't valid UTF-8, since it may read the file's sides.
func reportedBinary(validUTF8 bool, gitBinary func() bool) bool {
	return !validUTF8 && gitBinary()
}

// gitCallsContentBinary reports whether git calls content binary: a NUL byte
// in its first gitBinaryProbe bytes.
func gitCallsContentBinary(content []byte) bool {
	return bytes.IndexByte(content[:min(len(content), gitBinaryProbe)], 0) >= 0
}

// visibleText is text as check and rule verify send it to a provider: each
// NUL byte written as \0, and each byte that isn't UTF-8 as \xNN, where a
// JSON request would turn it into U+FFFD without a trace. The model can
// then quote a line as it was sent, and its quote be found. No newline
// changes, so lines keep their numbers. Valid UTF-8 with no NUL byte is
// returned unchanged, so its hashes and cache keys stay the same.
func visibleText(s string) string {
	if utf8.ValidString(s) {
		if !strings.Contains(s, "\x00") {
			return s
		}
		return strings.ReplaceAll(s, "\x00", `\0`)
	}
	var b strings.Builder
	for s != "" {
		r, size := utf8.DecodeRuneInString(s)
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[0])
		case r == 0:
			b.WriteString(`\0`)
		default:
			b.WriteString(s[:size])
		}
		s = s[size:]
	}
	return b.String()
}

// visibleHunks applies visibleText to the lines of diff's hunks, the `@@`
// lines included, whose function heading git may cut within a character,
// and to any text before the first `diff --git` header. The header lines of
// a section, which name its paths, are left as they are, so the paths the
// evaluator matches against a source's directory and those CHK004 names are
// the diff's own. A diff that is valid UTF-8 with no NUL byte is returned
// unchanged.
func visibleHunks(diff string) string {
	if utf8.ValidString(diff) && !strings.Contains(diff, "\x00") {
		return diff
	}
	var b strings.Builder
	for _, sec := range splitDiffSections(diff) {
		inHunks := !strings.HasPrefix(sec, "diff --git ")
		for _, line := range strings.SplitAfter(sec, "\n") {
			if strings.HasPrefix(line, "@@") {
				inHunks = true
			}
			if inHunks {
				line = visibleText(line)
			}
			b.WriteString(line)
		}
	}
	return b.String()
}

// sectionObjectIDs reads the pre-image and post-image object IDs of the
// `index <old>..<new>[ <mode>]` line among section's header lines.
func sectionObjectIDs(section string) (oldID, newID string, ok bool) {
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "@@") {
			break
		}
		rest, found := strings.CutPrefix(line, "index ")
		if !found {
			continue
		}
		ids, _, _ := strings.Cut(rest, " ")
		oldID, newID, found = strings.Cut(ids, "..")
		if !found || !isHexID(oldID) || !isHexID(newID) {
			return "", "", false
		}
		return oldID, newID, true
	}
	return "", "", false
}

// isHexID reports whether id is an object ID as a diff prints it: lowercase
// hexadecimal, abbreviated or not.
func isHexID(id string) bool {
	if id == "" {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// blobHead returns the first gitBinaryProbe bytes of the blob id. An
// all-zero id, an absent side, is empty.
func (s diffSides) blobHead(id string) ([]byte, error) {
	if strings.Trim(id, "0") == "" {
		return nil, nil
	}
	return gitHead(s.ctx, s.repoDir, gitBinaryProbe, "cat-file", "blob", id)
}

// gitHead runs a git command in repoDir and returns the first n bytes of its
// stdout, stopping it once they are read.
func gitHead(ctx context.Context, repoDir string, n int, args ...string) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoDir
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	buf := make([]byte, n)
	k, readErr := io.ReadFull(out, buf)
	if readErr == nil {
		cancel() // the rest isn't needed
		_ = cmd.Wait()
		return buf, nil
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return buf[:k], nil
}

// worktreeHead returns the first n bytes of the working tree file at the
// repository-relative slash path rel. It reads only inside repoDir and
// refuses a path of which any element, the file included, is a symbolic link
// or a junction, and a file that is not a regular one.
func worktreeHead(repoDir, rel string, n int) ([]byte, error) {
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", repoDir, err)
	}
	defer func() { _ = root.Close() }()
	if err := checkNoLinkBelow(root, rel); err != nil {
		return nil, fmt.Errorf("reading %s: %w", rel, err)
	}
	name := filepath.FromSlash(rel)
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", rel, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", rel, err)
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, n)
	k, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("reading %s: %w", rel, err)
	}
	return buf[:k], nil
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
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("git %s: %s", args[0], msg)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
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
