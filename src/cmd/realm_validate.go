package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/realmlint"
	"github.com/SteerSpec/strspc-manager/src/remote"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/rulelint"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// realmValidatorSet holds the linters used by realm validate.
// When recursive is true, ruleLinter.LintRealm provides cross-entity
// reference checks (RL012) across the full realm tree.
type realmValidatorSet struct {
	realmLinter *realmlint.RealmLinter
	ruleLinter  *rulelint.Linter
}

// newRealmValidator creates linters for the realm in dir; every schema fetcher
// also gets schemaOpts (--core-version's release). Package-level so tests can
// override it.
var newRealmValidator = func(dir string, strict, recursive, core bool, schemaOpts []schema.Option) *realmValidatorSet {
	return buildRealmValidator(dir, strict, recursive, core, schemaOpts, fetchRealmDependency)
}

// buildRealmValidator creates the linters of newRealmValidator. Every schema
// fetcher also gets schemaOpts, and deps fetches the realm's dependencies: doctor
// passes ones that never reach the network.
func buildRealmValidator(dir string, strict, recursive, core bool, schemaOpts []schema.Option, deps realmlint.DependencyFetcher) *realmValidatorSet {
	// A target qualified with a Realm of the tree reads as the bare ID
	// (RL016 to RL018), for the files linted one by one too.
	realmIDs := treeRealmIDs(dir)
	linters := func(opts []schema.Option, extra ...rulelint.Option) (*schema.Fetcher, *rulelint.Linter) {
		fetcher := newSchemaFetcher(append(slices.Clone(opts), schemaOpts...)...)
		return fetcher, rulelint.New(append([]rulelint.Option{
			rulelint.WithSchemaFetcher(fetcher),
			rulelint.WithStrict(strict),
			rulelint.WithRealmIDs(realmIDs...),
		}, extra...)...)
	}
	// A sub-realm that pins core under a parent that doesn't is checked only
	// against its own pin (by realm-lint here, and by rulelint.LintRealm when
	// recursive), even with core. Both call this only in that case: under a
	// parent that declares core, the sub-realm keeps the parent's linter, as
	// it must not repeat the dependency (RLM-027, RM032).
	subLinters := func(subDir string) (*schema.Fetcher, *rulelint.Linter) {
		return linters(schema.ForRealm(subDir))
	}
	fetcher, rl := linters(realmSchemaOptions(dir, core),
		rulelint.WithSubRealmLinters(func(subDir string) *rulelint.Linter {
			_, l := subLinters(subDir)
			return l
		}))

	realmOpts := []realmlint.Option{
		realmlint.WithSchemaFetcher(fetcher),
		realmlint.WithStrict(strict),
		realmlint.WithDependencyFetcher(deps),
		realmlint.WithSubRealmLinters(subLinters),
		entityLinting(recursive, rl),
	}

	return &realmValidatorSet{
		realmLinter: realmlint.New(realmOpts...),
		ruleLinter:  rl,
	}
}

// entityLinting says who lints the entity files during realm validate. When
// recursive, rulelint.LintRealm lints them across the tree, so realm-lint
// doesn't, and doesn't report skipping them (RM005 info); otherwise realm-lint
// lints them with rl.
func entityLinting(recursive bool, rl *rulelint.Linter) realmlint.Option {
	if recursive {
		return realmlint.WithEntityLintingDelegated()
	}
	return realmlint.WithRuleLinter(rl)
}

// fetchRealmDependency returns the directory holding a realm's dependency: a
// github:// source is downloaded into the user cache, and any other source must
// be a path relative to the realm. As in realm-resolve, a relative path may
// leave the realm directory, because a sibling realm is a valid dependency,
// but it must resolve inside the repository holding the realm (sourceRoot).
func fetchRealmDependency(ctx context.Context, realmDir string, dep entity.RealmDep) (string, error) {
	if dep.Source == "" {
		return "", errors.New("empty source")
	}
	// The source comes from realm.json and can reach diagnostics printed to a
	// terminal.
	if err := rejectControlChars("source", dep.Source); err != nil {
		return "", err
	}
	if !strings.HasPrefix(dep.Source, remote.Scheme) {
		if isRootedPath(dep.Source) || strings.Contains(dep.Source, "://") {
			return "", fmt.Errorf("unsupported source %q: use github:// or a relative path", dep.Source)
		}
		if strings.Contains(dep.Source, `\`) {
			return "", fmt.Errorf("source %q: %w", dep.Source, errBackslashSource)
		}
		// projectPath refuses a link or junction on the way where the system
		// needs it (Windows), as the walk of checkDependencySources does.
		p, err := projectPath(realmDir, dep.Source)
		if err != nil {
			return "", fmt.Errorf("local source: %w", err)
		}
		root, err := sourceRoot(realmDir, "")
		if err != nil {
			return "", fmt.Errorf("local source: %w", err)
		}
		if err := checkSourceInRoot(root, dep.Source, p); err != nil {
			return "", fmt.Errorf("local source: %w", err)
		}
		return p, nil
	}
	ref, err := remote.ParseGitHub(dep.Source)
	if err != nil {
		return "", err
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locating user cache: %w", err)
	}
	return newRemoteFetcher(filepath.Join(cacheDir, "strspc", "realms"), 0).EnsureDir(ctx, ref)
}

// remoteBaseURL is the GitHub API root the fetchers use; "" is the default.
// Package-level so tests can serve the API locally.
var remoteBaseURL = ""

// newRemoteFetcher returns a fetcher that sends the environment's token only to
// the owners it allows, because a github:// source can come from a realm.json
// the user only cloned.
func newRemoteFetcher(cacheDir string, ttl time.Duration) *remote.Fetcher {
	return &remote.Fetcher{
		BaseURL:     remoteBaseURL,
		Token:       remote.TokenFromEnv(),
		TokenOwners: remote.TokenOwnersFromEnv(),
		CacheDir:    cacheDir,
		TTL:         ttl,
	}
}

func newRealmValidateCmd() *cobra.Command {
	var (
		jsonOutput bool
		strict     bool
		recursive  bool
		core       bool
		explain    bool
		dirFlag    string
		coreVer    string
	)

	cmd := &cobra.Command{
		Use:   "validate [path]",
		Short: "Validate a Realm directory",
		Long: "Validate a SteerSpec Realm directory structure, realm.json, schemas, and entity files.\n\n" +
			"Schemas come from the core version the realm pins. Without a pin, the latest published " +
			"schemas are used. Only core itself and sub-realms may go without a pin (RLM-031): RM034 " +
			"is an error for any other realm with none.\n\n" +
			"With --recursive, also validates sub-realm directories declared in realm.json and checks " +
			"cross-entity references (e.g. supersedes) globally across the realm tree.\n\n" +
			"The Realm directory is the path argument or --dir, as on realm init and realm add, and " +
			"defaults to ./rules. Giving both with different directories is an error.\n\n" +
			"--core-version X.Y.Z (or latest) validates against that dev.steerspec.core release for this " +
			"run: its schemas, for the realm and its sub-realms, and the realm's github:// core dependency " +
			"moved to it when the realm is resolved. realm.json is not written, and its own dependency " +
			"checks still judge it as written. A branch, a commit, a prerelease, or a realm without a " +
			"github:// core dependency is refused with exit 2.",
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := realmValidateDir(args, dirFlag, cmd.Flags().Changed("dir"))
			if err != nil {
				return err
			}

			rf, err := checkValidatedRealm(dir)
			if err != nil {
				return fmt.Errorf("realm validate: %w", err)
			}

			ov, err := realmCoreOverride(cmd.Context(), rf, coreVer)
			if err != nil {
				return withExitCode(exitConfig, err)
			}

			vs := newRealmValidator(dir, strict, recursive, core, ov.schemaOpts())
			res := vs.realmLinter.Lint(cmd.Context(), dir)

			if recursive {
				realmRes := vs.ruleLinter.LintRealm(cmd.Context(), dir)
				mergeDiagnostics(res, realmRes)
			}
			if rf != nil {
				mergeDiagnostics(res, resolveValidatedRealm(cmd.Context(), dir, withCoreDependency(rf, ov.tag), strict))
			}

			w := cmd.OutOrStdout()
			if ov.tag != "" {
				lw := w
				if jsonOutput {
					lw = cmd.ErrOrStderr() // the JSON stays one document
				}
				writeln(lw, coreVersionLine(ov.tag, "realm.json pins core", ov.pinned))
			}

			if jsonOutput {
				if err := writeJSON(w, res, explain); err != nil {
					return err
				}
				if !res.OK() {
					return fmt.Errorf("realm validate found %d error(s)", len(res.Errors()))
				}
				return nil
			}

			if recursive {
				outputGroupedText(w, res, dir, explain)
			} else {
				outputDiagnostics(w, res, explain)
			}

			if !res.OK() {
				return fmt.Errorf("realm validate found %d error(s)", len(res.Errors()))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output diagnostics as JSON")
	cmd.Flags().BoolVar(&strict, "strict", false, "treat warnings as errors")
	cmd.Flags().BoolVar(&recursive, "recursive", false, "validate sub-realms and check cross-entity references globally")
	cmd.Flags().BoolVar(&core, "core", false, "path is the core realm: validate it against its own _schema/")
	cmd.Flags().BoolVar(&explain, "explain", false, "explain what each diagnostic code means and how to fix it")
	cmd.Flags().StringVar(&dirFlag, "dir", defaultRealmDir, "realm directory (same as the path argument)")
	cmd.Flags().StringVar(&coreVer, "core-version", "", "core release to validate against for this run, X.Y.Z or latest, instead of the realm.json pin; nothing is written")
	cmd.MarkFlagsMutuallyExclusive("core", "core-version")

	return cmd
}

// realmValidateDir returns the Realm directory realm validate checks: the path
// argument or --dir, which must name the same directory when both are given.
func realmValidateDir(args []string, dirFlag string, dirSet bool) (string, error) {
	if len(args) == 0 {
		return dirFlag, nil
	}
	if dirSet && !sameDir(args[0], dirFlag) {
		return "", fmt.Errorf("realm validate: path %q and --dir %q name different directories: pass one", args[0], dirFlag)
	}
	return args[0], nil
}

// sameDir reports whether a and b spell the same directory, relative to the
// working directory or absolute.
func sameDir(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		absA, absB = filepath.Clean(a), filepath.Clean(b)
	}
	return absA == absB
}

// diagKey identifies a diagnostic for deduplication.
type diagKey struct {
	Code     string
	Path     string
	Severity result.Severity
	Message  string
}

// mergeDiagnostics appends diagnostics from extra into base, skipping duplicates.
func mergeDiagnostics(base, extra *result.Result) {
	seen := make(map[diagKey]bool, len(base.Diagnostics))
	for _, d := range base.Diagnostics {
		seen[diagKey{d.Code, d.Path, d.Severity, d.Message}] = true
	}
	for _, d := range extra.Diagnostics {
		k := diagKey{d.Code, d.Path, d.Severity, d.Message}
		if !seen[k] {
			base.Add(d)
			seen[k] = true
		}
	}
}

// outputGroupedText prints diagnostics grouped by sub-realm with section headers.
// Falls back to outputDiagnostics if realm.json cannot be loaded or has no
// sub-realms.
func outputGroupedText(w io.Writer, res *result.Result, dir string, explain bool) {
	rf, err := entity.LoadRealm(filepath.Join(dir, "realm.json"))
	if err != nil || len(rf.SubRealms) == 0 {
		outputDiagnostics(w, res, explain)
		return
	}

	// Partition diagnostics by sub-realm path prefix.
	type group struct {
		label string
		diags []result.Diagnostic
	}
	rootGroup := &group{label: "Root realm"}
	subGroups := make(map[string]*group, len(rf.SubRealms))
	for _, sr := range rf.SubRealms {
		subGroups[sr] = &group{label: fmt.Sprintf("Sub-realm %q", sr)}
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		outputDiagnostics(w, res, explain)
		return
	}
	for _, d := range res.Diagnostics {
		if d.Path == "" {
			rootGroup.diags = append(rootGroup.diags, d)
			continue
		}
		// Diagnostic paths may have a ": <location>" suffix (e.g.
		// "file.json: rules[0].id"). Strip it before resolving.
		filePath := d.Path
		if idx := strings.Index(filePath, ": "); idx > 0 {
			filePath = filePath[:idx]
		}
		absPath, err := filepath.Abs(filePath)
		if err != nil {
			rootGroup.diags = append(rootGroup.diags, d)
			continue
		}
		matched := false
		for _, sr := range rf.SubRealms {
			srPrefix := filepath.Join(absDir, sr)
			if strings.HasPrefix(absPath, srPrefix+string(filepath.Separator)) || absPath == srPrefix {
				subGroups[sr].diags = append(subGroups[sr].diags, d)
				matched = true
				break
			}
		}
		if !matched {
			rootGroup.diags = append(rootGroup.diags, d)
		}
	}

	// Print each group.
	p := newDiagnosticPrinter(w, explain)
	groups := make([]*group, 0, 1+len(rf.SubRealms))
	groups = append(groups, rootGroup)
	for _, sr := range rf.SubRealms {
		groups = append(groups, subGroups[sr])
	}

	for _, g := range groups {
		if len(g.diags) == 0 {
			continue
		}
		writeln(w, brandStyle.Render(fmt.Sprintf("── %s ──", g.label)))
		for i := range g.diags {
			p.print(&g.diags[i])
		}
		writeln(w)
	}

	if p.errors == 0 && p.warnings == 0 {
		writeln(w, brandStyle.Render("No errors or warnings found"))
		return
	}

	summary := fmt.Sprintf("%d error(s), %d warning(s)", p.errors, p.warnings)
	if p.errors > 0 {
		writeln(w, brandStyle.Render(summary))
	} else {
		writeln(w, descStyle.Render(summary))
	}
}
