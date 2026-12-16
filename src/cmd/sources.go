package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/realmresolve"
	"github.com/SteerSpec/strspc-manager/src/remote"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// The kinds of path strspc sources --local lists.
const (
	sourceKindConfig     = "config"
	sourceKindRuleSource = "rule_source"
	sourceKindManifest   = "realm_manifest"
	sourceKindSubRealm   = "sub_realm"
	sourceKindDependency = "dependency"
	sourceKindParent     = "parent_manifest"
	// sourceKindDepProbe is the realm.json of a local dependency, or of a
	// sub-realm of one, that check reads to find further local dependencies
	// before resolving (checkDependencySources), whether or not anything
	// names the dependency, and whether or not the file is there.
	sourceKindDepProbe = "dependency_manifest"
	sourceKindCache    = "cache"
	sourceKindLink     = "link"
	sourceKindRemote   = "remote"
)

// sourcePath is one path strspc would read.
type sourcePath struct {
	// Path is slash-separated and relative to the root when inside it,
	// absolute otherwise; for kind remote, the github:// source.
	Path string `json:"path"`
	Kind string `json:"kind"`
	// Origin is the path, as Path gives it, of the file that declared it:
	// the config or a realm.json. For a link, the path read through it.
	Origin string `json:"origin"`
	// Exists is false for a path strspc looks for and reads when it is
	// there: a parent realm.json that may list the realm as a sub-realm, or
	// .strspc/cache.
	Exists bool `json:"exists"`
}

// sourcesFor are the operations sources --local lists the reads of. check
// and refs read the same local paths: both load the config, resolve its
// sources and their realms through checkRun, and validate them.
var sourcesFor = []string{"check", "refs"}

func newSourcesCmd() *cobra.Command {
	var (
		local  bool
		forOp  string
		format string
		from   string
	)
	cmd := &cobra.Command{
		Use:   "sources",
		Short: "List the local paths strspc check or refs would read",
		Long: `List every local path strspc check (or strspc refs) reads to find its rules,
resolved by the same code as those commands: .strspc/config.yaml, each local
rule source, the realm.json of each realm and sub-realm under them, their local
dependencies, the dependencies an inherits or extends note reaches, and the
parent realm.json strspc looks for above each realm, or above a source that has
none. A directory entry means everything under it; each link under it is listed
with its target. Paths outside the root that strspc only looks for, such as a
parent realm.json above it, aren't listed: a pull request can't change them. github:// sources and dependencies are listed with kind
remote and never fetched: the command makes no network request.

Each entry has a path (relative to the root when inside it, absolute otherwise),
a kind (config, cache, rule_source, realm_manifest, sub_realm, dependency,
dependency_manifest, parent_manifest, link, link_target, remote), the origin that declared it, and
whether it exists. Kind cache covers .strspc/cache, from which check reads
github:// sources when they are there, and .strspc/cache.db, the evaluation
cache whose verdicts check reuses, with the files its store creates next to it
(.recover.lock, .recover.tmp); each is listed even when absent, so a tree that
adds one can be told. A link inside the root is listed with its target.

--format json (the default) prints {"for": ..., "paths": [...]}. --format nul
prints, for each entry, its path, kind, origin and exists (true or false), each
followed by a NUL byte.

It fails, printing nothing, when the resolution fails or is ambiguous: a source
that doesn't exist, a path that leaves the root, a link out of it, a manifest
with duplicate keys or keys that only match a field case-insensitively. The
config and each manifest are validated against their schemas when those are
cached (no request is made); without them, strspc check validates.

--for check (the default) or refs: both read the same paths today.
--from resolves against another tree, such as a checkout of a pull request's
base, as if run there.

Examples:
  strspc sources --local
  strspc sources --local --for refs --format nul
  strspc sources --local --from ../base`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !local {
				return withExitCode(exitConfig, errors.New("only --local is supported: list the local paths with strspc sources --local"))
			}
			if !slices.Contains(sourcesFor, forOp) {
				return withExitCode(exitConfig, fmt.Errorf("invalid --for %q: must be check or refs", printableText(forOp)))
			}
			if format != "json" && format != "nul" {
				return withExitCode(exitConfig, fmt.Errorf("invalid --format %q: must be json or nul", printableText(format)))
			}
			root := from
			if root == "" {
				root = "."
			}
			paths, err := localSourcePaths(cmd.Context(), root, forOp)
			if err != nil {
				return withExitCode(exitConfig, err)
			}
			// Written whole, only once everything resolved: a failure
			// prints nothing.
			var buf bytes.Buffer
			if format == "json" {
				out := struct {
					For   string       `json:"for"`
					Paths []sourcePath `json:"paths"`
				}{forOp, paths}
				enc := json.NewEncoder(&buf)
				enc.SetIndent("", "  ")
				if err := enc.Encode(out); err != nil {
					return withExitCode(exitOutput, err)
				}
			} else {
				for _, p := range paths {
					for _, f := range []string{p.Path, p.Kind, p.Origin, fmt.Sprint(p.Exists)} {
						buf.WriteString(f)
						buf.WriteByte(0)
					}
				}
			}
			if _, err := cmd.OutOrStdout().Write(buf.Bytes()); err != nil {
				return withExitCode(exitOutput, err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "list the local paths (required)")
	cmd.Flags().StringVar(&forOp, "for", "check", "the command whose reads to list: check or refs")
	cmd.Flags().StringVar(&format, "format", "json", "output format: json or nul")
	cmd.Flags().StringVar(&from, "from", "", "resolve against this tree instead of the working directory")
	return cmd
}

// offlineDiagnostics drops from diags the errors of an offline resolution
// that only say a remote realm wasn't fetched: RR012 for a github://
// dependency, and RR013 for an inherits that goes through one. Any other
// error stays, so the listing fails.
func offlineDiagnostics(diags []result.Diagnostic) []result.Diagnostic {
	remoteIDs := map[string]bool{}
	for _, d := range diags {
		if isUnfetchedRemote(&d) {
			var id string
			if _, err := fmt.Sscanf(d.Message, "dependency %q:", &id); err == nil {
				remoteIDs[id] = true
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(diags), func(d result.Diagnostic) bool {
		switch {
		case isUnfetchedRemote(&d):
			return true
		case d.Code == "RR013":
			for id := range remoteIDs {
				if strings.Contains(d.Message, "dependency "+id+" of realm ") && strings.HasSuffix(d.Message, "could not be resolved") {
					return true
				}
			}
		}
		return false
	})
}

// evalCacheFiles are the paths below .strspc that check reads, other than the
// config: the cache of github:// sources, the evaluation cache
// (openEvalCache), and the files evalcache creates next to it while
// recovering a corrupt store.
var evalCacheFiles = []string{"cache", evalCacheName, evalCacheName + ".recover.lock", evalCacheName + ".recover.tmp"}

// isUnfetchedRemote reports whether d only says that a valid github://
// dependency wasn't fetched. A malformed reference or another scheme stays
// an error, as check refuses it.
func isUnfetchedRemote(d *result.Diagnostic) bool {
	return d.Code == "RR012" && strings.Contains(d.Path, "://") && checkRemoteSource(d.Path) == nil
}

// sourceLister collects the paths of one listing.
type sourceLister struct {
	// validator checks each manifest read against its schema, offline.
	validator *schemaValidator
	root      string // absolute, links resolved
	given     string // absolute, as given: a link above the root stays

	paths []sourcePath
	seen  map[string]bool
}

// rel returns p as a listing shows it, and whether it is inside the root.
func (l *sourceLister) rel(p string) (string, bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.ToSlash(p), false
	}
	for _, root := range []string{l.root, l.given} {
		r, err := filepath.Rel(root, abs)
		if err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r) {
			return filepath.ToSlash(r), true
		}
	}
	return filepath.ToSlash(abs), false
}

// add lists the local path p. A path inside the root that a link leads to is
// listed with the link; a link out of the root, or a declared path outside
// it, is an error.
func (l *sourceLister) add(p, kind, origin string, declared bool) error {
	shown, inside := l.rel(p)
	if !inside && declared {
		return fmt.Errorf("%s %s is outside %s", kind, printableText(shown), printableText(l.root))
	}
	exists := true
	if _, err := os.Lstat(p); err != nil {
		if !errors.Is(err, os.ErrNotExist) || (kind != sourceKindParent && kind != sourceKindCache && kind != sourceKindDepProbe) {
			return fmt.Errorf("%s %s: %w", kind, printableText(shown), err)
		}
		exists = false
	}
	if inside && exists {
		if err := l.addLinks(shown); err != nil {
			return err
		}
	}
	key := shown + "\x00" + kind
	if l.seen[key] {
		return nil
	}
	l.seen[key] = true
	l.paths = append(l.paths, sourcePath{Path: shown, Kind: kind, Origin: origin, Exists: exists})
	return nil
}

// addLinks lists each link on the way from the root to p, which is inside
// it, with the path it leads to. A link that leads out of the root is an
// error: the gate couldn't restore what it reads.
func (l *sourceLister) addLinks(shown string) error {
	return l.addLinksAt(shown, 0)
}

// maxLinkHops bounds a chain of links, as the system bounds it.
const maxLinkHops = 40

// addLinksAt is addLinks for a path reached through depth links: each link
// on the way is listed, then each link on the way to the path it names, so
// every hop of a chain is listed, not only its first link and last target.
func (l *sourceLister) addLinksAt(shown string, depth int) error {
	if depth > maxLinkHops {
		return fmt.Errorf("%s is reached through more than %d links", printableText(shown), maxLinkHops)
	}
	cur := l.root
	for _, part := range strings.Split(filepath.FromSlash(shown), string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("looking at %s: %w", printableText(cur), err)
		}
		if !isLinkOrJunction(cur, fi.Mode()) {
			continue
		}
		target, err := linkTarget(cur)
		if err != nil {
			return fmt.Errorf("following the link %s: %w", printableText(cur), err)
		}
		linkShown, _ := l.rel(cur)
		targetShown, inside := l.rel(target)
		if !inside {
			return fmt.Errorf("the link %s leads out of %s, to %s", printableText(linkShown), printableText(l.root), printableText(targetShown))
		}
		for _, e := range []sourcePath{{linkShown, sourceKindLink, shown, true}, {targetShown, sourceKindLink + "_target", linkShown, true}} {
			if key := e.Path + "\x00" + e.Kind; !l.seen[key] {
				l.seen[key] = true
				l.paths = append(l.paths, e)
			}
		}
		// The next hop: the path the link names, which may itself be, or
		// go through, a link.
		named, err := os.Readlink(cur)
		if err != nil {
			return fmt.Errorf("reading the link %s: %w", printableText(cur), err)
		}
		next, err := resolveLinkTarget(cur, named, runtime.GOOS == "windows")
		if err != nil {
			return fmt.Errorf("following the link %s: %w", printableText(cur), err)
		}
		nextShown, inside := l.rel(next)
		if !inside {
			return fmt.Errorf("the link %s names %s, outside %s", printableText(linkShown), printableText(nextShown), printableText(l.root))
		}
		if nextShown != targetShown {
			if err := l.addLinksAt(nextShown, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// linkTarget returns the path the link or junction at link leads to, with
// every link on the way resolved, or an error when that can't be told for
// certain. It reads the link (os.Readlink reads junctions too, which
// filepath.EvalSymlinks leaves as they are), resolves the target it names
// (resolveLinkTarget), and checks it against the path the system opens
// through the link (linkFinalPath): they must be the same. A target that is
// the link itself, or is still reached through a link or junction, is an
// error.
func linkTarget(link string) (string, error) {
	t, err := os.Readlink(link)
	if err != nil {
		return "", err
	}
	named, err := resolveLinkTarget(link, t, runtime.GOOS == "windows")
	if err != nil {
		return "", err
	}
	computed, err := filepath.EvalSymlinks(named)
	if err != nil {
		return "", err
	}
	if computed, err = filepath.Abs(computed); err != nil {
		return "", err
	}
	final, err := linkFinalPath(link)
	if err != nil {
		return "", fmt.Errorf("finding the path it opens: %w", err)
	}
	if !sameLocation(final, computed) {
		return "", fmt.Errorf("it names %s but opens %s", printableText(computed), printableText(final))
	}
	if sameLocation(final, link) {
		return "", errors.New("it leads to itself")
	}
	vol := filepath.VolumeName(final)
	cur := vol + string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(final[len(vol):], string(filepath.Separator)), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return "", err
		}
		if isLinkOrJunction(cur, fi.Mode()) {
			return "", fmt.Errorf("its target %s is reached through another link or junction", printableText(final))
		}
	}
	return final, nil
}

// resolveLinkTarget returns the path t, the target the link at link names,
// stands for. A relative target (no volume, no leading separator) is taken
// from the link's directory. On Windows only a drive-absolute target such as
// C:\x is taken as it is, after the \??\ prefix a junction stores; a rooted
// one (\x), a drive-relative one (C:x), a volume GUID, a UNC path or any other
// NT path depends on more than the link and is refused.
func resolveLinkTarget(link, t string, onWindows bool) (string, error) {
	if !onWindows {
		if strings.HasPrefix(t, "/") {
			return filepath.Clean(t), nil
		}
		return filepath.Join(filepath.Dir(link), t), nil
	}
	if rest, ok := strings.CutPrefix(t, `\??\`); ok {
		if !isDriveAbsolute(rest) {
			return "", fmt.Errorf("its target %s isn't a path on a drive", printableText(t))
		}
		return filepath.Clean(rest), nil
	}
	switch {
	case isDriveAbsolute(t):
		return filepath.Clean(t), nil
	case len(t) >= 2 && t[1] == ':', strings.HasPrefix(t, `\`), strings.HasPrefix(t, "/"):
		return "", fmt.Errorf("its target %s is rooted, drive-relative, a volume or a UNC path", printableText(t))
	}
	return filepath.Join(filepath.Dir(link), t), nil
}

// samePathAs reports whether a and b are the same absolute path.
func samePathAs(a, b string) bool {
	x, err1 := filepath.Abs(a)
	y, err2 := filepath.Abs(b)
	return err1 == nil && err2 == nil && sameLocation(x, y)
}

// isDriveAbsolute reports whether p is a Windows path such as C:\x.
func isDriveAbsolute(p string) bool {
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z')
}

// sameLocation reports whether a and b, absolute paths, name the same location,
// ignoring case on Windows.
func sameLocation(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (l *sourceLister) addRemote(source, origin string) error {
	if err := checkRemoteSource(source); err != nil {
		return fmt.Errorf("%s, declared in %s: %w", printableText(source), printableText(origin), err)
	}
	key := source + "\x00" + sourceKindRemote
	if !l.seen[key] {
		l.seen[key] = true
		l.paths = append(l.paths, sourcePath{Path: source, Kind: sourceKindRemote, Origin: origin, Exists: true})
	}
	return nil
}

// checkRemoteSource refuses a source that isn't local and isn't a github://
// reference check would fetch: another scheme, or a malformed reference.
func checkRemoteSource(source string) error {
	if !strings.HasPrefix(source, remote.Scheme) {
		return errors.New("unsupported source: only local paths and github:// references are read")
	}
	if _, err := remote.ParseGitHub(source); err != nil {
		return fmt.Errorf("malformed github:// reference: %w", err)
	}
	return nil
}

// addManifest lists dir/realm.json, after checking its keys, and, with deps,
// its remote dependencies. check resolves every dependency of a source realm
// and of its sub-realms (resolveRealmDeps), so theirs are listed; of a
// dependency's manifest it reads only those an inherits or extends note
// names (walkDependencies), which the dependency walk lists itself.
func (l *sourceLister) addManifest(dir string, rf *entity.RealmFile, origin string, deps bool) (string, error) {
	path := filepath.Join(dir, "realm.json")
	if err := l.add(path, sourceKindManifest, origin, true); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", printableText(path), err)
	}
	shown, _ := l.rel(path)
	if err := l.validate(path, data); err != nil {
		return "", err
	}
	if err := checkJSONKeys(data); err != nil {
		return "", fmt.Errorf("%s: %w", printableText(shown), err)
	}
	if rf != nil && deps {
		for _, dep := range rf.Dependencies {
			if !isLocalSource(dep.Source) {
				if err := l.addRemote(dep.Source, shown); err != nil {
					return "", err
				}
			}
		}
	}
	return shown, nil
}

// addParents lists the realm.json strspc looks for above the realm in dir:
// one that lists it as a sub-realm chooses its schemas, and its standards
// apply (entity.ParentRealm). Like schemaValidator.listingRealm, the look
// goes up while each manifest lists the directory below it.
func (l *sourceLister) addParents(dir, origin string) error {
	v := newSchemaValidator(context.Background())
	for depth := 0; depth < maxSubRealmDepth; depth++ {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		path := filepath.Join(parent, "realm.json")
		if _, inside := l.rel(path); !inside {
			return nil // a pull request can't change it
		}
		if err := l.addProbe(path, origin); err != nil {
			return err
		}
		next, lists := v.listingRealm(dir)
		if !lists {
			return nil
		}
		dir = next
	}
	return nil
}

// addProbe lists path, a realm.json strspc reads when it is there, after
// checking its keys.
func (l *sourceLister) addProbe(path, origin string) error {
	if err := l.add(path, sourceKindParent, origin, false); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading %s: %w", printableText(path), err)
	}
	if err := l.validate(path, data); err != nil {
		return err
	}
	if err := checkJSONKeys(data); err != nil {
		shown, _ := l.rel(path)
		return fmt.Errorf("%s: %w", printableText(shown), err)
	}
	return nil
}

// validate checks data, the manifest at path, against its schema when the
// schema is at hand without the network (SEC-006): a manifest it refuses is
// refused here, as check refuses it.
func (l *sourceLister) validate(path string, data []byte) error {
	if l.validator == nil {
		return nil
	}
	if err := l.validator.validateRealmManifest(path, data); err != nil && !errors.Is(err, errSchemaUnavailable) {
		shown, _ := l.rel(path)
		return fmt.Errorf("validating %s: %w", printableText(shown), err)
	}
	return nil
}

// addGoverning lists the realm.json strspc looks for above dir, a local rule
// source that holds none: the schemas of each entity file come from the
// nearest manifest at or above its directory (realmDirOf). Those inside dir
// are covered by dir's entry; those outside the root, which a pull request
// can't change, aren't listed.
func (l *sourceLister) addGoverning(dir, origin string) error {
	if _, err := os.Lstat(filepath.Join(dir, "realm.json")); err == nil {
		return nil
	}
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		path := filepath.Join(d, "realm.json")
		if _, inside := l.rel(path); !inside {
			return nil
		}
		if err := l.addProbe(path, origin); err != nil {
			return err
		}
		if _, err := os.Lstat(path); err == nil || filepath.Dir(d) == d {
			return nil
		}
	}
}

// addLinksUnder lists each link below dir, a directory whose content strspc
// reads, with its target; one that leads out of the root is an error. The
// walk doesn't follow links: a directory link is listed, and its target is
// then a directory entry of its own.
func (l *sourceLister) addLinksUnder(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walking %s: %w", printableText(dir), err)
		}
		if p == dir {
			return nil
		}
		// As projectPath judges links: a Windows junction is one too.
		mode := d.Type()
		if mode&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			if fi, err := os.Lstat(p); err == nil {
				mode = fi.Mode()
			}
		}
		if !isLinkOrJunction(p, mode) {
			return nil
		}

		shown, inside := l.rel(p)
		if !inside {
			return fmt.Errorf("%s is outside %s", printableText(shown), printableText(l.root))
		}
		if err := l.addLinks(shown); err != nil {
			return err
		}
		if d.IsDir() {
			return fs.SkipDir // never walk through a link
		}
		return nil
	})
}

// localSourcePaths lists what check reads under root to find its rules,
// through the run check makes, offline.
func localSourcePaths(ctx context.Context, root, forOp string) ([]sourcePath, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", printableText(root), err)
	}
	given := abs
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, fmt.Errorf("resolving %s: %w", printableText(root), err)
	}
	l := &sourceLister{root: abs, given: given, seen: map[string]bool{}, validator: newSchemaValidator(ctx)}
	l.validator.fetchOpts = []schema.Option{schema.WithClient(offlineHTTPClient())}

	// The config, read and parsed as check reads it. Its schema needs the
	// network; check validates it.
	configPath := filepath.Join(abs, ".strspc", "config.yaml")
	raw, err := readStrspcConfig(abs)
	if err != nil {
		return nil, err
	}
	if err := l.add(configPath, sourceKindConfig, "", true); err != nil {
		return nil, err
	}
	// SEC-004/SEC-006: validated against its schema when one is at hand
	// without the network (the cache), as check validates it; a config the
	// schema refuses is refused here too.
	cacheDir, _ := schemaCacheDir()
	if err := validateConfig(ctx, newConfigSchemaFetcher(abs, schema.WithClient(offlineHTTPClient())), cacheDir, raw); err != nil &&
		!errors.Is(err, errConfigSchemaUnavailable) {
		return nil, fmt.Errorf("validating the config: %w", err)
	}
	cfg, err := parseStrspcConfig(raw)
	if err != nil {
		return nil, err
	}
	configShown, _ := l.rel(configPath)
	// check reads github:// sources from .strspc/cache when they are there
	// (newRemoteFetcher), and reuses the verdicts of .strspc/cache.db
	// (openEvalCache), whose bbolt store also uses the files next to it: a
	// tree that holds any of them chooses what check reads or decides.
	cacheFiles := evalCacheFiles
	if forOp == "refs" {
		cacheFiles = evalCacheFiles[:1] // refs opens no evaluation cache
	}
	for _, name := range cacheFiles {
		if err := l.add(filepath.Join(abs, ".strspc", name), sourceKindCache, configShown, true); err != nil {
			return nil, err
		}
	}

	r := &checkRun{ctx: ctx, out: io.Discard, errOut: io.Discard, cwd: abs, opts: checkOptions{format: formatHuman}, offline: true}
	if err := r.useConfig(cfg); err != nil {
		return nil, err
	}
	for _, e := range r.entries {
		if !isLocalSource(e.Source) {
			if err := l.addRemote(e.Source, configShown); err != nil {
				return nil, err
			}
			continue
		}
		dir, err := r.sourceDir(e)
		if err != nil {
			return nil, fmt.Errorf("rule source %s: %w", printableText(e.Source), err)
		}
		if err := l.add(dir, sourceKindRuleSource, configShown, true); err != nil {
			return nil, err
		}
		if err := l.addGoverning(dir, configShown); err != nil {
			return nil, err
		}
	}
	if err := r.resolveSources(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, resolutionSummary(r.resolutionDiags))
	}
	for _, rf := range r.resolved {
		shown, inside := l.rel(rf.Path)
		if !inside {
			return nil, fmt.Errorf("rule file %s is outside %s", printableText(shown), printableText(abs))
		}
		if err := l.addLinks(shown); err != nil {
			return nil, err
		}
	}

	deps := map[string][]depRealm{}
	// The manifest declaring each dependency, by realm ID, for its origin.
	declaredBy := map[string]string{}
	for _, source := range sortedKeys(r.realmTrees) {
		t := r.realmTrees[source]
		manifest, err := l.addManifest(t.dir, t.manifest, configShown, true)
		if err != nil {
			return nil, err
		}
		if err := l.addParents(t.dir, manifest); err != nil {
			return nil, err
		}
		for _, dep := range t.manifest.Dependencies {
			if _, ok := declaredBy[dep.RealmID]; !ok {
				declaredBy[dep.RealmID] = manifest
			}
		}
		for _, sub := range t.resolved.SubRealms {
			if err := l.add(sub.Dir, sourceKindSubRealm, manifest, true); err != nil {
				return nil, err
			}
			subManifest, err := l.addManifest(sub.Dir, sub.Realm, manifest, true)
			if err != nil {
				return nil, err
			}
			for _, dep := range sub.Realm.Dependencies {
				if _, ok := declaredBy[dep.RealmID]; !ok {
					declaredBy[dep.RealmID] = subManifest
				}
			}
		}
		deps[source] = sourceDependencies(source, t)
	}
	// Before resolving, check walks every local dependency of each source
	// realm and of its sub-realms, transitively, reading each realm.json
	// it finds to refuse a bad source further on (checkDependencySources).
	// Those manifests are read whatever names the dependency, so they are
	// listed whatever names it; the files are only read, not validated.
	seenDeps := &dirSet{}
	for _, source := range sortedKeys(r.realmTrees) {
		t := r.realmTrees[source]
		root := "" // a downloaded realm's, as check walks it
		if isLocalSource(source) {
			var err error
			if root, err = sourceRoot(t.dir, r.cwd); err != nil {
				return nil, fmt.Errorf("source %s: %w", printableText(source), err)
			}
		}
		var probeErr error
		err := walkDependencySourcesIn(root, t.dir, t.manifest, seenDeps, func(manifest, origin string) {
			if probeErr != nil {
				return
			}
			if samePathAs(manifest, filepath.Join(t.dir, "realm.json")) {
				return
			}
			if shown, _ := l.rel(manifest); l.seen[shown+"\x00"+sourceKindManifest] {
				return // a source sub-realm's, listed already
			}
			originShown, _ := l.rel(origin)
			probeErr = l.add(manifest, sourceKindDepProbe, originShown, true)
		})
		if probeErr != nil {
			return nil, probeErr
		}
		if err != nil {
			return nil, fmt.Errorf("source %s: %w", printableText(source), err)
		}
	}
	for _, source := range sortedKeys(deps) {
		err := r.walkDependencies(deps[source], func(d depRealm, walked bool) error {
			if walked {
				return nil
			}
			return l.addDependency(d.realm, declaredBy[d.realm.Realm.Realm.ID])
		}, func(d depRealm, res *result.Result) error {
			// check leaves these to checkConsumed; the listing fails on any
			// that isn't only an unfetched remote.
			if msg := resolutionSummary(offlineDiagnostics(res.Diagnostics)); msg != "" {
				from, _ := l.rel(d.realm.Dir)
				return fmt.Errorf("resolving the dependencies of %s: %s", printableText(from), msg)
			}
			return nil
		}, func(d depRealm, decl entity.RealmDep, resolved bool) error {
			from, _ := l.rel(filepath.Join(d.realm.Dir, "realm.json"))
			if _, ok := declaredBy[decl.RealmID]; !ok {
				declaredBy[decl.RealmID] = from
			}
			switch {
			case !isLocalSource(decl.Source):
				return l.addRemote(decl.Source, from)
			case !resolved:
				return fmt.Errorf("dependency %s of %s, which an inherits or extends note names, doesn't resolve", printableText(decl.RealmID), printableText(from))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	// Last: every directory whose content is read is known. A link target
	// that is a directory is read like the one linked to it, and sweeping
	// may add more: the list is walked as it grows.
	swept := map[string]bool{}
	for i := 0; i < len(l.paths); i++ {
		p := l.paths[i]
		dir := filepath.Join(abs, filepath.FromSlash(p.Path))
		switch p.Kind {
		case sourceKindRuleSource, sourceKindSubRealm, sourceKindDependency:
		case sourceKindLink + "_target":
			if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
				continue
			}
		default:
			continue
		}
		if swept[p.Path] {
			continue
		}
		swept[p.Path] = true
		if err := l.addLinksUnder(dir); err != nil {
			return nil, err
		}
	}
	return l.paths, nil
}

// addDependency lists a local dependency: its directory, its manifest, the
// parent manifest looked for above it, and its sub-realms.
func (l *sourceLister) addDependency(d *realmresolve.ResolvedRealm, origin string) error {
	if err := l.add(d.Dir, sourceKindDependency, origin, true); err != nil {
		return err
	}
	shown, _ := l.rel(d.Dir)
	manifest, err := l.addManifest(d.Dir, d.Realm, shown, false)
	if err != nil {
		return err
	}
	if err := l.addSubRealms(d.Dir, d.Realm, manifest, 0); err != nil {
		return err
	}
	return l.addParents(d.Dir, manifest)
}

// addSubRealms lists the sub-realms rf, the manifest of the realm in dir,
// declares, and theirs, as check validates a dependency's tree
// (validateRealmTree): each directory and manifest, which must load.
func (l *sourceLister) addSubRealms(dir string, rf *entity.RealmFile, origin string, depth int) error {
	if len(rf.SubRealms) > 0 && depth >= maxSubRealmDepth {
		return fmt.Errorf("sub-realms of %s are nested more than %d deep", printableText(origin), maxSubRealmDepth)
	}
	for _, name := range rf.SubRealms {
		if !isSubRealmName(name) {
			return fmt.Errorf("%s lists sub-realm %q, which is not the name of a directory next to it", printableText(origin), printableText(name))
		}
		subDir, err := subRealmDir(dir, name)
		if err != nil {
			return fmt.Errorf("%s lists %w", printableText(origin), err)
		}
		if err := l.add(subDir, sourceKindSubRealm, origin, true); err != nil {
			return err
		}
		srf, err := entity.LoadRealm(filepath.Join(subDir, "realm.json"))
		if err != nil {
			return fmt.Errorf("sub-realm %s of %s: %w", printableText(name), printableText(origin), err)
		}
		subManifest, err := l.addManifest(subDir, srf, origin, false)
		if err != nil {
			return err
		}
		if err := l.addSubRealms(subDir, srf, subManifest, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// resolutionSummary is the error diagnostics of a failed resolution, on one
// line.
func resolutionSummary(diags []result.Diagnostic) string {
	var msgs []string
	for _, d := range diags {
		if d.Severity == result.Error {
			msgs = append(msgs, d.Code+" "+sanitizeLine(d.Message))
		}
	}
	return strings.Join(msgs, "; ")
}

// checkJSONKeys refuses JSON whose objects hold a key twice, or two keys
// that encoding/json would take for one, or a key encoding/json would match
// to a field of another spelling: an upper-case ASCII letter, or a letter
// such as the Kelvin sign or the long s that folds to an ASCII one. strspc
// reads manifests with encoding/json, which takes the last of duplicates and
// matches keys case-insensitively; another reader wouldn't.
func checkJSONKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var walk func() error
	walk = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'):
			keys := map[string]string{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return err
				}
				k, _ := kt.(string)
				if bad := foldedKey(k); bad != "" {
					return fmt.Errorf("key %q %s", k, bad)
				}
				fold := strings.ToLower(k)
				if prev, ok := keys[fold]; ok {
					return fmt.Errorf("key %q is given twice (also as %q)", k, prev)
				}
				keys[fold] = k
				if err := walk(); err != nil {
					return err
				}
			}
			_, err := dec.Token() // }
			return err
		case json.Delim('['):
			for dec.More() {
				if err := walk(); err != nil {
					return err
				}
			}
			_, err := dec.Token() // ]
			return err
		}
		return nil
	}
	if err := walk(); err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	return nil
}

// foldedKey says why encoding/json could match k to a field of another
// spelling, or "" when it can't.
func foldedKey(k string) string {
	for _, c := range k {
		switch {
		case c >= 'A' && c <= 'Z':
			return "has an upper-case letter, which encoding/json matches to a lower-case field"
		case c >= utf8.RuneSelf:
			for f := unicode.SimpleFold(c); f != c; f = unicode.SimpleFold(f) {
				if f < utf8.RuneSelf {
					return fmt.Sprintf("holds %U, which encoding/json folds to %q", c, f)
				}
			}
		}
	}
	return ""
}
