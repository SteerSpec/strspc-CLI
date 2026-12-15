package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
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
)

// baseEntry is a file of the base tree, as git ls-tree lists it.
type baseEntry struct {
	mode, kind, sha string
}

// errDiffLink and errDiffSubmodule refuse what diff can't compare.
var (
	errDiffLink      = errors.New("is a link, which strspc diff doesn't follow")
	errDiffSubmodule = errors.New("is a submodule, whose files strspc diff can't compare")
)

// gitError is a failed git command with what git printed.
type gitError struct {
	args  string
	cause error
}

// Unwrap returns the git failure, so callers can inspect it with errors.Is and
// errors.As (CONV-004).
func (e *gitError) Unwrap() error { return e.cause }

func (e *gitError) Error() string {
	var exitErr *exec.ExitError
	if isExitError(e.cause, &exitErr) {
		if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
			return fmt.Sprintf("git %s: %s", e.args, msg)
		}
	}
	return fmt.Sprintf("git %s: %s", e.args, e.cause)
}

// gitOutput runs git in repoDir and returns its standard output.
func gitOutput(repoDir string, args ...string) ([]byte, error) {
	out, err := exec.Command("git", append([]string{"-C", repoDir}, args...)...).Output()
	if err != nil {
		return nil, &gitError{args: strings.Join(args, " "), cause: err}
	}
	return out, nil
}

// listBase returns the files of ref's tree under rel, a slash path relative
// to the repository root, keyed by their path from that root, byte for byte:
// -z keeps git from quoting a name, and rel is a path, not a pattern. A path
// absent at ref gives no entry, and an unknown ref is an error, as is a link
// or a submodule on the way to rel or at rel (baseOnTheWay).
func listBase(ref, rel, repoDir string) (map[string]baseEntry, error) {
	out, err := gitOutput(repoDir, "--literal-pathspecs", "ls-tree", "-r", "-z", ref, "--", rel)
	if err != nil {
		var exitErr *exec.ExitError
		if isExitError(err, &exitErr) && bytes.Contains(exitErr.Stderr, []byte("Not a valid object name")) {
			return nil, fmt.Errorf("invalid git ref %q: %s", ref, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, fmt.Errorf("listing %s at %s: %w", rel, ref, err)
	}
	entries, err := parseLsTree(ref, out)
	if err != nil {
		return nil, err
	}
	if err := baseOnTheWay(ref, rel, repoDir); err != nil {
		return nil, err
	}
	return entries, nil
}

// baseOnTheWay refuses a link or a submodule at ref on the way to rel, the
// path diff compares, or at rel: what the base held behind it can't be
// listed at rel, so nothing would be compared with it. A path absent at ref,
// or under a regular file there, is new.
func baseOnTheWay(ref, rel, repoDir string) error {
	if rel == "." {
		return nil
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		out, err := gitOutput(repoDir, "--literal-pathspecs", "ls-tree", "-z", ref, "--", p)
		if err != nil {
			return fmt.Errorf("listing %s at %s: %w", p, ref, err)
		}
		entries, err := parseLsTree(ref, out)
		if err != nil {
			return err
		}
		e, ok := entries[p]
		switch {
		case !ok:
			return nil
		case e.kind == "commit":
			return fmt.Errorf("%s at the base %w", p, errDiffSubmodule)
		case e.kind == "tree":
			continue
		case e.mode == "120000":
			return fmt.Errorf("%s at the base %w", p, errDiffLink)
		default:
			return nil
		}
	}
	return nil
}

// parseLsTree parses the -z output of git ls-tree, keyed by path.
func parseLsTree(ref string, out []byte) (map[string]baseEntry, error) {
	entries := map[string]baseEntry{}
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, p, ok := bytes.Cut(rec, []byte{'\t'})
		fields := strings.Fields(string(meta))
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("git ls-tree %s: unexpected entry %q", ref, rec)
		}
		entries[string(p)] = baseEntry{mode: fields[0], kind: fields[1], sha: fields[2]}
	}
	return entries, nil
}

// readBlob returns the content of the blob sha.
func readBlob(sha, repoDir string) ([]byte, error) {
	return gitOutput(repoDir, "cat-file", "blob", sha)
}

// readBlobs returns the content of each blob of shas, by SHA, read through
// one git cat-file --batch rather than a process per blob.
func readBlobs(shas []string, repoDir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if len(shas) == 0 {
		return out, nil
	}
	var in bytes.Buffer
	seen := map[string]bool{}
	for _, sha := range shas {
		if !seen[sha] {
			seen[sha] = true
			in.WriteString(sha)
			in.WriteByte('\n')
		}
	}
	cmd := exec.Command("git", "-C", repoDir, "cat-file", "--batch")
	cmd.Stdin = &in
	raw, err := cmd.Output()
	if err != nil {
		return nil, &gitError{args: "cat-file --batch", cause: err}
	}
	for len(raw) > 0 {
		header, rest, ok := bytes.Cut(raw, []byte{'\n'})
		if !ok {
			return nil, fmt.Errorf("git cat-file --batch: truncated output")
		}
		fields := strings.Fields(string(header))
		if len(fields) != 3 {
			return nil, fmt.Errorf("git cat-file --batch: %q", header)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size+1 > len(rest) {
			return nil, fmt.Errorf("git cat-file --batch: bad size in %q", header)
		}
		if fields[1] != "blob" {
			return nil, fmt.Errorf("git cat-file --batch: %s is a %s, not a blob", fields[0], fields[1])
		}
		out[fields[0]] = rest[:size:size]
		raw = rest[size+1:]
	}
	for _, sha := range shas {
		if _, ok := out[sha]; !ok {
			return nil, fmt.Errorf("git cat-file --batch: no content for %s", sha)
		}
	}
	return out, nil
}

// isEntityFileName reports whether a file of this name is an entity file to
// compare, as the resolver's walk reads it: any .json file but realm.json.
func isEntityFileName(name string) bool {
	return strings.HasSuffix(name, ".json") && name != "realm.json"
}

// underSchemaDir reports whether the slash path p is in a _schema directory,
// which the resolver's walk skips.
func underSchemaDir(p string) bool {
	return slices.Contains(strings.Split(path.Dir(p), "/"), "_schema")
}

// isJSONName reports whether name ends in .json in any case. A link or
// special file of such a name is refused below a tree's root: no reader
// follows it, so what it holds can't be compared.
func isJSONName(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".json")
}

// baseEntityFiles returns the entity files of base, regular files keyed by
// their slash path from the repository root. It refuses a submodule, whose
// files the head side can't be compared with, and a link named *.json:
// keeping, deleting, replacing or renaming it can't be compared with what it
// held, as rulediff refuses it (RD000). Other links are never read.
func baseEntityFiles(base map[string]baseEntry) (map[string]baseEntry, error) {
	files := map[string]baseEntry{}
	for p, e := range base {
		switch {
		case e.kind == "commit":
			return nil, fmt.Errorf("%s at the base %w", p, errDiffSubmodule)
		case e.kind != "blob":
			continue
		case e.mode != "100644" && e.mode != "100755":
			if isJSONName(path.Base(p)) {
				return nil, fmt.Errorf("%s at the base %w", p, errDiffLink)
			}
			continue
		case underSchemaDir(p) || !isEntityFileName(path.Base(p)):
			continue
		}
		files[p] = e
	}
	return files, nil
}

// repoPath returns p relative to the repository root repoDir, as a slash
// path, from p as given. No component of p may be a link inside a git work
// tree (refuseLinksInRepository), or the base would be read at the link's
// target, possibly another repository, rather than at p.
func repoPath(p, repoDir string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", p, err)
	}
	if err := refuseLinksInRepository(abs, repoDir); err != nil {
		return "", fmt.Errorf("path %s: %w", p, err)
	}
	root, err := os.Stat(repoDir)
	if err != nil {
		return "", fmt.Errorf("accessing %s: %w", repoDir, err)
	}
	var rest []string
	for d := abs; ; {
		if fi, err := os.Stat(d); err == nil && os.SameFile(fi, root) {
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", fmt.Errorf("%s is outside the git repository %s", p, repoDir)
		}
		rest = append([]string{filepath.Base(d)}, rest...)
		d = parent
	}
	if len(rest) == 0 {
		return ".", nil
	}
	return strings.Join(rest, "/"), nil
}

// checkHeadLink refuses the link p in the head tree when it is named *.json
// in any case, as the resolver's walk does, and leaves any other link alone:
// it is never followed, read or looked at, and whatever is behind it doesn't
// count.
func checkHeadLink(p string) error {
	if isJSONName(filepath.Base(p)) {
		return fmt.Errorf("%s %w", p, errDiffLink)
	}
	return nil
}

// refuseLinksInRepository refuses abs when one of its components is a link
// below a repository root: a link in the repository, including one to another
// repository's root. A repository root is a directory with a .git entry, read
// from the file system alone so that no git error lets a link through, or
// repoDir, the root git named, which needn't have one. A link above every repository
// root, such as macOS's /var, leads to the repository rather than inside it.
func refuseLinksInRepository(abs, repoDir string) error {
	root, err := os.Stat(repoDir)
	if err != nil {
		return fmt.Errorf("accessing %s: %w", repoDir, err)
	}
	// isRoot reports whether dir is a repository root: one with a .git entry,
	// or the one git named, which may have none (GIT_DIR, core.worktree).
	isRoot := func(dir string) bool {
		if hasGitEntry(dir) {
			return true
		}
		fi, err := os.Stat(dir)
		return err == nil && os.SameFile(fi, root)
	}
	vol := filepath.VolumeName(abs)
	cur := vol + string(filepath.Separator)
	inRepo := isRoot(cur)
	for _, name := range strings.Split(abs[len(vol):], string(filepath.Separator)) {
		if name == "" {
			continue
		}
		next := filepath.Join(cur, name)
		fi, err := os.Lstat(next)
		if err != nil {
			return fmt.Errorf("accessing %s: %w", next, err)
		}
		if inRepo && isLinkOrJunction(next, fi.Mode()) {
			return fmt.Errorf("%s %w", next, errDiffLink)
		}
		cur = next
		inRepo = inRepo || isRoot(cur)
	}
	return nil
}

// hasGitEntry reports whether dir holds a .git entry, or can't tell: an error
// other than its absence counts as one, so that the check fails closed.
func hasGitEntry(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return !errors.Is(err, fs.ErrNotExist)
}

// baseTree is the base of a diff written to a temporary directory: the
// regular files the base holds under the compared path, and the realm.json at
// the base of every directory above it, up to the repository root, each at
// its path from the root. A Realm's contributors are read there (CTRB-005), so
// a change can't widen the list its own notes are checked against: the
// manifests above the compared path give a sub-realm its parent's list
// (CTRB-006).
type baseTree struct {
	// root is the repository root in the tree. It sits one directory below
	// the temporary directory, which holds no realm.json, so a lookup of a
	// parent manifest above the root finds none.
	root string
	tmp  string
	// ids holds, by realm ID, the slash paths of the directories of the
	// Realms the base holds with that ID, and dirs the ID of the Realm in
	// each: a Realm ID can be held twice, and each Realm is told by its own
	// manifest.
	ids  map[string][]string
	dirs map[string]string
	// linked holds the directories of the realm.json links the base holds
	// outside the Realms the diff compares, which no list is read from.
	linked []string
	// entries are the files the base holds in the whole repository, by
	// slash path, and entityIDs, read from them when first needed, the files
	// holding each entity ID.
	entries   map[string]baseEntry
	entityIDs map[string][]string
	repoDir   string
	// blobs caches blob contents by SHA, read in batches (readBlobs).
	blobs map[string][]byte
}

// blob returns the content of the blob sha, from the cache when prefetch
// read it.
func (t *baseTree) blob(sha string) ([]byte, error) {
	if data, ok := t.blobs[sha]; ok {
		return data, nil
	}
	data, err := readBlob(sha, t.repoDir)
	if err != nil {
		return nil, err
	}
	t.blobs[sha] = data
	return data, nil
}

// prefetch reads the blobs of shas the cache doesn't hold, in one batch.
func (t *baseTree) prefetch(shas []string) error {
	var missing []string
	seen := map[string]bool{}
	for _, sha := range shas {
		if _, ok := t.blobs[sha]; !ok && !seen[sha] {
			seen[sha] = true
			missing = append(missing, sha)
		}
	}
	got, err := readBlobs(missing, t.repoDir)
	if err != nil {
		return err
	}
	maps.Copy(t.blobs, got)
	return nil
}

func (t *baseTree) close() { _ = os.RemoveAll(t.tmp) }

// path returns the path in the tree of full, a slash path from the
// repository root.
func (t *baseTree) path(full string) string {
	return filepath.Join(t.root, filepath.FromSlash(full))
}

// contributorsOf returns the contributors of the Realm holding full, a slash
// path from the repository root, as the base has them (realmContributorsOf).
func (t *baseTree) contributorsOf(full string) ([]entity.Contributor, error) {
	list, err := realmContributorsOf(t.path(full), t.root)
	if err != nil {
		return nil, fmt.Errorf("contributors of %s at the base: %w", full, err)
	}
	return list, nil
}

// errRealmBoundaryMove refuses a change that moves rules the base holds,
// from a Realm with a contributor list, into a Realm whose list the base
// doesn't give: one the base doesn't know, or one with no contributors. A
// Realm whose ID the change renames is one the base doesn't know. Their new
// entries couldn't be checked against the list of the Realm they come from
// (RD023). Structural changes and content edits go in separate changes.
var errRealmBoundaryMove = errors.New("moves rules the base holds into a Realm with no contributor list at the base, or renames their Realm, in the same change as it edits them: split the change, making the structural one (adding, renaming or moving the Realm, with its contributors) first, then edit the rules")

// errRealmWithoutID refuses a file whose Realm's realm.json in the work tree
// has no Realm ID: no base list can be matched to it (RD023).
var errRealmWithoutID = errors.New("is in a Realm whose realm.json has no Realm ID, so no contributor list can be matched to it: give the Realm its ID")

// withAddedByContributors adds to opts the contributors RD037 checks an
// added_by change of the entity file full against (CTRB-011): those of the
// Realm holding full in the base tree, the manifest nearest it there, a
// sub-realm's being its parent's (entity.RealmContributors). A base Realm that
// declares none gives an empty list, so only a change of case passes; a file
// in no base Realm gets no list, and RD037 falls back on RD023's.
func (t *baseTree) withAddedByContributors(opts []rulediff.Option, full string) ([]rulediff.Option, error) {
	dir, err := realmDirOf(t.path(full), t.root)
	if err != nil || dir == "" {
		return opts, err
	}
	list, err := entity.RealmContributors(dir)
	if err != nil {
		return nil, fmt.Errorf("reading the contributors of the base realm in %s: %w", dir, err)
	}
	if list == nil {
		list = []entity.Contributor{}
	}
	return append(opts, rulediff.WithAddedByContributors(list)), nil
}

// contributorsFor returns the contributors RD023 checks the entity file full
// (a slash path from the repository root, at headPath in the work tree,
// headData its content) against, all from the base (CTRB-005).
//
//   - A file the base holds at the same path, in the same Realm, takes that
//     Realm's base list.
//   - A new file, its entity unknown to the base anywhere in the repository,
//     takes the base lists of the Realm holding its path at the base and of
//     the Realm with the head's ID (or its parent, for a new sub-realm), as in
//     strspc-manager's CompareDir. With neither, it is unchecked, as there.
//   - Otherwise the file's entity comes from the base: from another path, from
//     another Realm, or both. Its list is never the head's choice alone: it is
//     the base list of the Realm that held the entity, with that of the Realm
//     holding its path at the base, and, when the entity leaves its Realm, the
//     head Realm's base list. A head Realm that is new to the base, or has no
//     list there, can't take in rules from a Realm with a list
//     (errRealmBoundaryMove); rules from Realms with none move freely.
func (t *baseTree) contributorsFor(full, headPath, repoDir string, headData []byte) ([]entity.Contributor, error) {
	baseList, err := t.contributorsOf(full)
	if err != nil {
		return nil, err
	}
	baseRel, baseID, err := t.realmOf(full)
	if err != nil {
		return nil, err
	}
	headDir, err := realmDirOf(headPath, repoDir)
	if err != nil {
		return nil, fmt.Errorf("the Realm of %s: %w", full, err)
	}
	var headRel, headID string
	if headDir != "" {
		headRel = relSlash(resolvedPath(repoDir), headDir)
		meta, err := realmManifestOf(headPath, repoDir)
		if err != nil {
			return nil, fmt.Errorf("the Realm of %s: %w", full, err)
		}
		headID = meta.ID
	}
	// A head realm.json with no Realm ID can't be matched to any list: it
	// is refused, as a linked one would be when the base holds a link.
	if headDir != "" && headID == "" {
		if len(t.linked) > 0 {
			return nil, fmt.Errorf("%s is in a Realm with no ID at %s while the base holds %s/realm.json as a link, which %w",
				full, headRel, t.linked[0], errDiffLink)
		}
		return nil, fmt.Errorf("%s %w", full, errRealmWithoutID)
	}
	// A linked manifest isn't read, so the base can't say which Realm it
	// is: while the base holds one, the head's Realm must be a Realm the
	// base holds readably in the same directory with the same ID, or the
	// link could be it, or the parent whose list it takes.
	if len(t.linked) > 0 && headID != "" && t.dirs[headRel] != headID {
		return nil, fmt.Errorf("%s is in the Realm %s, which the base doesn't hold readably at %s while it holds %s/realm.json as a link, which %w",
			full, headID, headRel, t.linked[0], errDiffLink)
	}
	origins, err := t.originsOf(full, headData)
	if err != nil {
		return nil, err
	}
	// Every candidate origin, before any is set aside: one under a linked
	// manifest has a Realm the base can't read.
	for _, o := range origins {
		for _, d := range t.linked {
			if d == "." || strings.HasPrefix(o, d+"/") {
				return nil, fmt.Errorf("%s comes from %s, under %s/realm.json at the base, which %w", full, o, d, errDiffLink)
			}
		}
	}
	sameRealm := baseRel == headRel && baseID == headID
	// Only the entity the base holds at full, and nowhere else, keeps its
	// Realm's list as is: another entity swapped into its path keeps the
	// lists of the Realms it comes from.
	if sameRealm && (len(origins) == 0 || len(origins) == 1 && origins[0] == full) {
		return baseList, nil
	}
	headList, known, err := t.realmList(headID)
	if err != nil {
		return nil, err
	}
	if len(origins) == 0 {
		// A new file: as in strspc-manager.
		if known {
			return bothContributorLists(baseList, headList), nil
		}
		return baseList, nil
	}
	// An entity ID is unique within a Realm (RLM-013): when the base held it
	// in the head's Realm, that is where it moved from, and a file of the
	// same ID another Realm deleted is no source of it.
	if len(origins) > 1 {
		var own []string
		for _, o := range origins {
			if dir, id, err := t.realmOf(o); err != nil {
				return nil, err
			} else if dir == headRel && id == headID && headID != "" {
				own = append(own, o)
			}
		}
		if len(own) > 0 {
			origins = own
		}
	}
	lists := [][]entity.Contributor{baseList}
	crosses, listed := false, false
	for _, o := range origins {
		l, err := t.contributorsOf(o)
		if err != nil {
			return nil, err
		}
		_, id, err := t.realmOf(o)
		if err != nil {
			return nil, err
		}
		lists = append(lists, l)
		crosses = crosses || id != headID
		listed = listed || len(l) > 0
	}
	if crosses {
		switch {
		case known && len(headList) > 0:
			lists = append(lists, headList)
		case listed:
			return nil, fmt.Errorf("%s %w", full, errRealmBoundaryMove)
		}
		// From Realms with no list to one with none: nothing to check, as
		// in strspc-manager.
	}
	return strictestLists(lists...), nil
}

// realmOf returns the slash path of the directory and the ID of the Realm
// that holds full at the base, both "" when none does.
func (t *baseTree) realmOf(full string) (dir, id string, err error) {
	d, err := realmDirOf(t.path(full), t.root)
	if err != nil {
		return "", "", fmt.Errorf("the Realm of %s at the base: %w", full, err)
	}
	if d == "" {
		return "", "", nil
	}
	dir = relSlash(t.root, d)
	return dir, t.dirs[dir], nil
}

// originsOf returns the slash paths of the base files the entity of headData
// comes from, none when it is new. An entity ID is unique within a Realm
// only (RLM-013), and a Realm-qualified one changes with the move it would
// have to find, so origins are told by ID and by what the head still holds:
//   - full alone, when the base holds the same entity there: edited in place;
//   - else every base file holding that ID whose path no longer holds it in
//     the work tree (deleted, holding another entity, or a link): a move
//     takes the entity from where it was, and a copy still in place, such as
//     another Realm's entity of the same ID, is no source.
//
// A head file with no entity ID to match comes from the base file at full,
// if any.
func (t *baseTree) originsOf(full string, headData []byte) ([]string, error) {
	ef, err := entity.Parse(headData)
	if err != nil || ef.Entity.ID == "" {
		if t.entries[full].kind == "blob" {
			return []string{full}, nil
		}
		return nil, nil //nolint:nilerr // no entity to have come from anywhere; Compare reports the file
	}
	id := ef.Entity.ID
	// Edited in place, the common case: the base file at full holds the
	// entity, and no other file need be read.
	if e := t.entries[full]; isRegularBlob(e) && isEntityFileName(path.Base(full)) && !underSchemaDir(full) {
		data, err := t.blob(e.sha)
		if err != nil {
			return nil, fmt.Errorf("reading %s at the base: %w", full, err)
		}
		if bf, err := entity.Parse(data); err == nil && bf.Entity.ID == id {
			return []string{full}, nil
		}
	}
	if t.entityIDs == nil {
		var files, shas []string
		for _, p := range slices.Sorted(maps.Keys(t.entries)) {
			e := t.entries[p]
			// Regular files only. A link's blob is its target, not an
			// entity; the file it points to, when in the repository, is
			// read on its own. Skipped rather than refused: one outside
			// the compared directory is none of the diff's business, and
			// one inside it is refused by the listing of that directory.
			if !isRegularBlob(e) || underSchemaDir(p) || !isEntityFileName(path.Base(p)) {
				continue
			}
			files = append(files, p)
			shas = append(shas, e.sha)
		}
		// Read in one batch, and not cached: the index keeps the IDs only.
		blobs, err := readBlobs(shas, t.repoDir)
		if err != nil {
			return nil, fmt.Errorf("reading the entity files at the base: %w", err)
		}
		ids := map[string][]string{}
		for i, p := range files {
			if bf, err := entity.Parse(blobs[shas[i]]); err == nil && bf.Entity.ID != "" {
				ids[bf.Entity.ID] = append(ids[bf.Entity.ID], p)
			}
		}
		t.entityIDs = ids
	}
	held := t.entityIDs[id]
	if slices.Contains(held, full) {
		return []string{full}, nil
	}
	var origins []string
	for _, p := range held {
		still, err := t.headHolds(p, id)
		if err != nil {
			return nil, err
		}
		if !still {
			origins = append(origins, p)
		}
	}
	return origins, nil
}

// headHolds reports whether the work tree holds the entity id at the slash
// path p, a regular file reached through no link: a link on the way, or a
// path that is gone, holds nothing, as a link is never followed.
func (t *baseTree) headHolds(p, id string) (bool, error) {
	cur := resolvedPath(t.repoDir)
	parts := strings.Split(p, "/")
	for i, name := range parts {
		cur = filepath.Join(cur, name)
		fi, err := os.Lstat(cur)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return false, nil
		case err != nil:
			return false, fmt.Errorf("accessing %s: %w", cur, err)
		case isLinkOrJunction(cur, fi.Mode()):
			return false, nil
		case i < len(parts)-1 && !fi.IsDir(), i == len(parts)-1 && !fi.Mode().IsRegular():
			return false, nil
		}
	}
	data, err := os.ReadFile(cur)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", cur, err)
	}
	ef, err := entity.Parse(data)
	return err == nil && ef.Entity.ID == id, nil
}

// strictestLists returns the contributors in every non-empty list: the
// lists RD023 applies together, none widening another.
func strictestLists(lists ...[]entity.Contributor) []entity.Contributor {
	var out []entity.Contributor
	for _, l := range lists {
		out = bothContributorLists(out, l)
	}
	return out
}

// realmList returns the base list of the Realm id, or of its parent when the
// base holds that and not id (a new sub-realm, CTRB-006), and whether the
// base holds either.
func (t *baseTree) realmList(id string) ([]entity.Contributor, bool, error) {
	if id == "" {
		return nil, false, nil
	}
	// Climb the whole ID ancestry to the nearest Realm the base holds, as
	// strspc-manager's CompareDir does since v1.68.0.
	dirs := t.ids[id]
	for len(dirs) == 0 {
		if len(t.linked) > 0 {
			// A linked manifest isn't read, so its Realm ID is unknown: it
			// could be this level of the chain, whose list climbing past it
			// would miss. Only an ID the base resolves at its own level is
			// safe.
			return nil, false, fmt.Errorf("the Realm %s could be the one of a realm.json the base holds as a link (%s/realm.json), which %w",
				id, t.linked[0], errDiffLink)
		}
		k := strings.LastIndex(id, ".")
		if k <= 0 {
			return nil, false, nil
		}
		id = id[:k]
		dirs = t.ids[id]
	}
	// A Realm ID the base holds twice gives the lists of both.
	var lists [][]entity.Contributor
	for _, dir := range dirs {
		list, err := t.contributorsOf(path.Join(dir, "realm.json"))
		if err != nil {
			return nil, false, err
		}
		lists = append(lists, list)
	}
	return strictestLists(lists...), true, nil
}

// bothContributorLists returns the contributors in both a and b, an empty
// list meaning no check; when neither is empty and they share no one, a list
// no added_by matches, as strspc-manager's bothLists.
func bothContributorLists(a, b []entity.Contributor) []entity.Contributor {
	switch {
	case len(a) == 0:
		return b
	case len(b) == 0:
		return a
	}
	var out []entity.Contributor
	for _, x := range a {
		if entity.FindContributor(b, x.ID) != nil {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		out = []entity.Contributor{{ID: "none:"}}
	}
	return out
}

// relSlash returns p relative to root as a slash path, "." for root.
func relSlash(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(rel)
}

// writeBaseTree writes base, the entries ls-tree listed at ref under relDir,
// and every realm.json at ref, wherever it is, read in one batch. One that
// isn't a regular file, in a Realm the diff compares (comparesRealm), fails,
// as diff can't tell which Realm its files belong to; one elsewhere is
// recorded, and a rule moved from under it refused (contributorsFor). Only
// regular files are written, so no link of the base is followed or recreated,
// and all through an os.Root, so nothing is written outside the tree.
func writeBaseTree(base map[string]baseEntry, ref, relDir, repoDir string) (*baseTree, error) {
	tmp, err := os.MkdirTemp("", "strspc-diff-base-")
	if err != nil {
		return nil, fmt.Errorf("creating the base tree: %w", err)
	}
	t := &baseTree{tmp: tmp, ids: map[string][]string{}, dirs: map[string]string{}, repoDir: repoDir, blobs: map[string][]byte{}}
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	t.root = filepath.Join(tmp, "repo")
	if err := os.Mkdir(t.root, 0o700); err != nil {
		t.close()
		return nil, fmt.Errorf("creating the base tree: %w", err)
	}
	root, err := os.OpenRoot(t.root)
	if err != nil {
		t.close()
		return nil, fmt.Errorf("opening the base tree: %w", err)
	}
	defer func() { _ = root.Close() }()

	// Every realm.json the base holds, in the compared path or not: those
	// above it give a sub-realm its parent's list (CTRB-006), and any of them
	// can be the Realm a file is moved into (contributorsFor).
	entries := maps.Clone(base)
	out, err := gitOutput(repoDir, "ls-tree", "-r", "-z", ref)
	if err != nil {
		t.close()
		return nil, fmt.Errorf("listing the manifests at %s: %w", ref, err)
	}
	all, err := parseLsTree(ref, out)
	if err != nil {
		t.close()
		return nil, fmt.Errorf("listing the manifests at %s: %w", ref, err)
	}
	for p, e := range all {
		if path.Base(p) == "realm.json" {
			entries[p] = e
		}
	}
	t.entries = all

	var shas []string
	for _, full := range slices.Sorted(maps.Keys(entries)) {
		e := entries[full]
		if e.kind == "commit" {
			t.close()
			return nil, fmt.Errorf("%s at the base %w", full, errDiffSubmodule)
		}
		// Regular files only: no link is recreated or followed. A manifest
		// that isn't one, in a Realm the diff compares, fails: skipped, its
		// Realm would look gone, and its files unchecked (RD023). One
		// elsewhere is recorded, and a file moved from under it refused.
		if !isRegularBlob(e) {
			if path.Base(full) == "realm.json" {
				if dir := path.Dir(full); comparesRealm(dir, relDir) {
					t.close()
					return nil, fmt.Errorf("%s at the base %w", full, errDiffLink)
				} else {
					t.linked = append(t.linked, dir)
				}
			}
			delete(entries, full)
			continue
		}
		shas = append(shas, e.sha)
	}
	if err := t.prefetch(shas); err != nil {
		t.close()
		return nil, fmt.Errorf("reading the base tree: %w", err)
	}
	for _, full := range slices.Sorted(maps.Keys(entries)) {
		data := t.blobs[entries[full].sha]
		if path.Base(full) == "realm.json" {
			if rf, err := entity.ParseRealm(data); err == nil && rf.Realm.ID != "" {
				dir := path.Dir(full)
				t.ids[rf.Realm.ID] = append(t.ids[rf.Realm.ID], dir)
				t.dirs[dir] = rf.Realm.ID
			}
		}
		name := filepath.FromSlash(full)
		if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.close()
			return nil, fmt.Errorf("writing the base tree: %w", err)
		}
		if err := root.WriteFile(name, data, 0o600); err != nil {
			t.close()
			return nil, fmt.Errorf("writing the base tree: %w", err)
		}
	}
	return t, nil
}

// compareBaseRealms compares the Realms of the base tree at relDir with those
// of headDir (rulediff.CompareRealms). The contributors new Realm Notes are
// checked against come from the base (CTRB-005): rulediff takes them from the
// base manifests, and falls back on the list of the Realm holding relDir at
// the base, which this passes.
func compareBaseRealms(t *baseTree, relDir, headDir string, strict bool) (*result.Result, error) {
	baseDir := t.path(relDir)
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("writing the base tree: %w", err)
	}
	contributors, err := t.contributorsOf(path.Join(relDir, "realm.json"))
	if err != nil {
		return nil, fmt.Errorf("contributors of %s: %w", headDir, err)
	}
	return rulediff.CompareRealms(baseDir, headDir, diffOpts(strict, contributors)...), nil
}

// standardFile reports whether the entity file full, at headPath in the work
// tree, is a Standard Realm's, for rulediff.WithStandardRealm. It asks
// strspc-manager's rulediff.StandardRealmFile, with the file's own directory
// as the compared one in head and, when the base held the file (baseData),
// in a directory holding the base's copy of the file and of the realm.json
// beside it: the base tree holds manifests only. Anything that can't be
// written or read counts as not standard, which keeps RULST-012 (fail
// closed), as StandardRealmFile does.
func (t *baseTree) standardFile(full, headPath string, inBase bool, baseData []byte) bool {
	headDir, name := filepath.Dir(headPath), filepath.Base(headPath)
	if !inBase {
		return rulediff.StandardRealmFile("", headDir, name)
	}
	dir, err := os.MkdirTemp(t.tmp, "standard-")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(dir) }()
	manifest, err := os.ReadFile(t.path(path.Join(path.Dir(full), "realm.json")))
	switch {
	case err == nil:
		if os.WriteFile(filepath.Join(dir, "realm.json"), manifest, 0o600) != nil {
			return false
		}
	case !errors.Is(err, fs.ErrNotExist):
		return false
	}
	if os.WriteFile(filepath.Join(dir, name), baseData, 0o600) != nil {
		return false
	}
	return rulediff.StandardRealmFile(dir, headDir, name)
}

// isRegularBlob reports whether e is a regular file, executable or not.
func isRegularBlob(e baseEntry) bool {
	return e.kind == "blob" && (e.mode == "100644" || e.mode == "100755")
}

// comparesRealm reports whether a Realm in dir is one a diff of relDir
// compares: dir is relDir, above it (its files' Realm or a parent's list,
// CTRB-006), or below it.
func comparesRealm(dir, relDir string) bool {
	switch {
	case dir == "." || relDir == "." || dir == relDir:
		return true
	case strings.HasPrefix(relDir, dir+"/"), strings.HasPrefix(dir, relDir+"/"):
		return true
	}
	return false
}

// joinRepo joins rel, relative to the compared directory, to its slash path
// from the repository root.
func joinRepo(relDir, rel string) string {
	if relDir == "." {
		return rel
	}
	return relDir + "/" + rel
}
