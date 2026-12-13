package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/remote"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// coreRulesRepo is the repository dev.steerspec.core is released from, with
// release tags vX.Y.Z.
var coreRulesRepo = remote.Ref{Owner: "SteerSpec", Repo: "strspc-rules"}

// coreVersionFlagHelp is the help of --core-version on check, refs and lint.
const coreVersionFlagHelp = "core rules release to use for this run, X.Y.Z or latest, instead of the one .strspc/config.yaml pins; the config is not changed"

// coreVersionHelp is the paragraph of check's and refs' help on
// --core-version.
const coreVersionHelp = "--core-version X.Y.Z (or latest) uses that dev.steerspec.core release for this run: the\n" +
	"github://SteerSpec/strspc-rules core source of the config and the core dependency of each\n" +
	"source realm move to it, and neither file is written. A branch, a commit, a prerelease, or a\n" +
	"config without a github:// core source is refused with exit 2.\n\n"

// errNoCoreSource refuses --core-version when the config has no core rule
// source from GitHub to override: a local core is the files it names.
var errNoCoreSource = errors.New("--core-version needs a github:// core rule source (" +
	"github://SteerSpec/strspc-rules@<ref>/rules/core) in .strspc/config.yaml to override; a local core path or no core source has no release to swap")

// resolveCoreVersion returns the core release tag --core-version names: X.Y.Z
// (or vX.Y.Z) as realm init --core-version takes it, or latest, resolved to
// the tag of core's latest release now. A branch, a commit, a prerelease or
// anything else that isn't a release is refused, as rule-diff's RD031
// refuses a changed github ref that isn't a release tag.
func resolveCoreVersion(ctx context.Context, v string) (string, error) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, remote.LatestRef) {
		if ctx == nil {
			ctx = context.Background()
		}
		tag, err := latestReleaseTag(ctx, coreRulesRepo, remote.TokenForOwner(coreRulesRepo.Owner))
		if err != nil {
			return "", fmt.Errorf("--core-version latest: resolving core's latest release (pass a release version such as 1.25.0 instead): %w", err)
		}
		t, err := coreTag(tag)
		if err != nil || strings.ContainsAny(t, "-+") {
			return "", fmt.Errorf("--core-version latest: core's latest release %q is not a release version X.Y.Z", printableText(tag))
		}
		return t, nil
	}
	tag, err := coreTag(v)
	if err != nil || strings.ContainsAny(tag, "-+") {
		return "", fmt.Errorf("invalid --core-version %q: must be a release version such as 1.25.0, or latest; a branch, a commit or a prerelease is not a core release", printableText(v))
	}
	return tag, nil
}

// coreRuleSourceRef parses source as a github:// reference to the core rules
// (SteerSpec/strspc-rules at rules/core).
func coreRuleSourceRef(source string) (remote.Ref, bool) {
	if !strings.HasPrefix(source, remote.Scheme) {
		return remote.Ref{}, false
	}
	ref, err := remote.ParseGitHub(source)
	if err != nil || !strings.EqualFold(ref.Owner, coreRulesRepo.Owner) || !strings.EqualFold(ref.Repo, coreRulesRepo.Repo) ||
		strings.Trim(ref.Path, "/") != "rules/core" {
		return remote.Ref{}, false
	}
	return ref, true
}

// applyCoreVersion points every core rule source of entries at the core
// release v names (resolveCoreVersion), for this run only, and returns that
// release's tag and the ref the config pinned. A config with no github://
// core source is refused first (errNoCoreSource), before latest is looked up.
func applyCoreVersion(ctx context.Context, entries []ruleresolve.SourceEntry, v string) (tag, pinned string, err error) {
	for _, e := range entries {
		if ref, ok := coreRuleSourceRef(e.Source); ok {
			pinned = ref.Ref
			break
		}
	}
	if pinned == "" {
		return "", "", errNoCoreSource
	}
	if tag, err = resolveCoreVersion(ctx, v); err != nil {
		return "", "", err
	}
	for i := range entries {
		if ref, ok := coreRuleSourceRef(entries[i].Source); ok {
			ref.Ref = tag
			entries[i].Source = ref.String()
		}
	}
	return tag, pinned, nil
}

// coreVersionLine names the core release a run used in place of the pinned
// one, for refs and lint, whose JSON is a list of diagnostics: it goes to
// stdout in human output and to stderr otherwise. pinnedBy says where the
// pin is, such as "the config pins" or "realm.json pins".
//
// pinned is read from the repository (a config ref, a realm.json source), so
// it is escaped (printableText) like every repository value printed.
func coreVersionLine(tag, pinnedBy, pinned string) string {
	if pinned == "" {
		return fmt.Sprintf("Core rules: %s (--core-version)", printableText(tag))
	}
	return fmt.Sprintf("Core rules: %s (--core-version; %s %s)", printableText(tag), pinnedBy, printableText(pinned))
}

// realmCorePin describes the dev.steerspec.core dependency of rf for lint's
// line: the ref of its github:// core source, which may float (latest) or
// differ from the version it declares, else, for a local source, the
// version declared; "" without one.
func realmCorePin(rf *entity.RealmFile) string {
	dep := corePin(rf)
	switch {
	case dep == nil:
		return ""
	case strings.HasPrefix(dep.Source, remote.Scheme):
		if ref, err := remote.ParseGitHub(dep.Source); err == nil {
			return "@" + ref.Ref
		}
		return dep.Source
	default:
		return "version " + dep.Version
	}
}

// withCoreDependency returns rf with its dev.steerspec.core dependency moved to
// the core release tag, when that dependency is a github:// core source: a
// copy, so the manifest as loaded is left alone. A manifest with no such
// dependency, or tag "", is returned as is. --core-version applies it to the
// manifest of each source realm, so that the rules reached through the realm's
// own core dependency are those of the same release as the config's core
// source.
func withCoreDependency(rf *entity.RealmFile, tag string) *entity.RealmFile {
	if rf == nil || tag == "" {
		return rf
	}
	i := slices.IndexFunc(rf.Dependencies, func(d entity.RealmDep) bool {
		_, ok := coreRuleSourceRef(d.Source)
		return d.RealmID == coreRealmID && ok
	})
	if i < 0 {
		return rf
	}
	out := *rf
	out.Dependencies = slices.Clone(rf.Dependencies)
	ref, _ := coreRuleSourceRef(out.Dependencies[i].Source)
	ref.Ref = tag
	out.Dependencies[i].Source = ref.String()
	out.Dependencies[i].Version = strings.TrimPrefix(tag, "v")
	return &out
}

// errNoRealmCoreSource refuses realm validate --core-version for a realm with
// no github:// core dependency to move: a local core is the files it names.
var errNoRealmCoreSource = errors.New("--core-version needs a github:// " + coreRealmID +
	" dependency (github://SteerSpec/strspc-rules@<ref>/rules/core) in realm.json to override; a local core path or no core dependency has no release to swap")

// realmCoreVersion is --core-version for a command that judges one realm:
// the release used, tag, and the realm's own pin as realmCorePin names it.
// Both are "" without the flag.
type realmCoreVersion struct{ tag, pinned string }

// schemaOpts selects the schemas of the release, none without the flag.
func (o realmCoreVersion) schemaOpts() []schema.Option {
	if o.tag == "" {
		return nil
	}
	return []schema.Option{schema.WithCoreVersion(strings.TrimPrefix(o.tag, "v"))}
}

// realmCoreOverride resolves --core-version v for the realm rf. The realm
// must depend on core from GitHub (errNoRealmCoreSource), which is checked
// before latest is looked up. v "" is no override.
func realmCoreOverride(ctx context.Context, rf *entity.RealmFile, v string) (realmCoreVersion, error) {
	if v == "" {
		return realmCoreVersion{}, nil
	}
	if rf == nil || withCoreDependency(rf, "v0.0.0") == rf {
		return realmCoreVersion{}, errNoRealmCoreSource
	}
	tag, err := resolveCoreVersion(ctx, v)
	if err != nil {
		return realmCoreVersion{}, err
	}
	return realmCoreVersion{tag: tag, pinned: realmCorePin(rf)}, nil
}
