package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/rulelint"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// newSchemaFetcher creates the schema fetcher used by lint and realm validate.
// Package-level so tests can override it.
var newSchemaFetcher = newCachedSchemaFetcher

// realmSchemaOptions selects the schemas for the realm in dir: those of the core
// version it pins or, with core, its own _schema/. Only the caller can make that
// choice, because a realm declares its own ID.
func realmSchemaOptions(dir string, core bool) []schema.Option {
	if core {
		return []schema.Option{schema.WithLocalDir(dir)}
	}
	return schema.ForRealm(dir)
}

func newLintCmd() *cobra.Command {
	var (
		crossRef      bool
		jsonOutput    bool
		strict        bool
		core          bool
		explain       bool
		schemaVersion string
		coreVersion   string
	)

	cmd := &cobra.Command{
		Use:   "lint [path]",
		Short: "Validate entity JSON files",
		Long: "Validate SteerSpec entity JSON files against schema and business rules. Accepts a single file or directory.\n\n" +
			"Schemas come from the core version pinned in the realm.json of the directory, or of the file's\n" +
			"directory. Without a pin, the latest published schemas are used. --core-version X.Y.Z (or\n" +
			"latest) uses that core release's schemas for this run instead, without changing realm.json.\n\n" +
			"When that directory holds a realm.json, lint also runs the checks that need the Realm, as realm\n" +
			"validate does: standard notes resolve against the declared standards (RL031), and the rules of\n" +
			"a Standard Realm, or of a code Realm, meet the rules of their kind (RL033 to RL041, RL045). Each\n" +
			"sub-realm is judged by its own manifest. For a single file only its own findings are reported;\n" +
			"with --cross-ref, only those of the files directly in the directory. A directory without a\n" +
			"realm.json gets none of these checks.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			inputPath := args[0]
			info, err := os.Stat(inputPath)
			if err != nil {
				return fmt.Errorf("accessing %s: %w", inputPath, err)
			}

			realmDir := inputPath
			if !info.IsDir() {
				realmDir = filepath.Dir(inputPath)
			}
			// --core-version selects the schemas of that core release for every
			// Realm linted, sub-realms included, in place of their pins.
			var coreOverride []schema.Option
			coreUsed, corePinned := "", ""
			if coreVersion != "" {
				if coreUsed, err = resolveCoreVersion(cmd.Context(), coreVersion); err != nil {
					return withExitCode(exitConfig, err)
				}
				coreOverride = []schema.Option{schema.WithCoreVersion(strings.TrimPrefix(coreUsed, "v"))}
				if rf, lerr := entity.LoadRealm(filepath.Join(realmDir, "realm.json")); lerr == nil {
					corePinned = realmCorePin(rf)
				}
			}
			// The Realm's kind turns off the body checks a Standard Realm's
			// wording is exempt from (RL021, RL026).
			// The IDs of the Realm tree: an `inherits` or `overrides` target
			// qualified with one names the same entity or rule as the bare ID
			// (RL016 to RL018).
			realmIDs := treeRealmIDs(realmDir)
			newLinter := func(schemaOpts []schema.Option, kind string) *rulelint.Linter {
				return rulelint.New(
					rulelint.WithSchemaFetcher(newSchemaFetcher(append(slices.Clip(schemaOpts), coreOverride...)...)),
					rulelint.WithStrict(strict),
					rulelint.WithSchemaVersion(schemaVersion),
					rulelint.WithRealmKind(kind),
					rulelint.WithRealmIDs(realmIDs...),
				)
			}
			rootOpts := realmSchemaOptions(realmDir, core)
			linter := newLinter(rootOpts, realmKindIn(realmDir))
			rootPin := corePinKey(realmDir)
			if core {
				rootPin = "core " + realmDir
			}

			var res *result.Result
			if info.IsDir() {
				if crossRef {
					res = linter.LintDir(cmd.Context(), inputPath)
					// LintDir reads only the files directly in the directory.
					dir := filepath.Clean(inputPath)
					addRealmChecks(res, inputPath, func(p string) bool { return filepath.Dir(filepath.Clean(p)) == dir })
				} else {
					res = lintDirPerFile(cmd.Context(), linter, inputPath, rootOpts, rootPin, newLinter)
					addRealmChecks(res, inputPath, func(string) bool { return true })
				}
			} else {
				data, readErr := os.ReadFile(inputPath)
				if readErr != nil {
					return fmt.Errorf("reading %s: %w", inputPath, readErr)
				}
				res = linter.LintBytes(cmd.Context(), data)
				// Add file path context to diagnostics.
				for i := range res.Diagnostics {
					if res.Diagnostics[i].Path == "" {
						res.Diagnostics[i].Path = inputPath
					} else {
						res.Diagnostics[i].Path = inputPath + ": " + res.Diagnostics[i].Path
					}
				}
				// The Realm-level checks of the file's own Realm, its findings only.
				file := filepath.Clean(inputPath)
				before := len(res.Diagnostics)
				addRealmChecks(res, realmDir, func(p string) bool { return filepath.Clean(p) == file })
				for i := before; i < len(res.Diagnostics); i++ {
					res.Diagnostics[i].Path = inputPath
				}
			}

			w := cmd.OutOrStdout()
			if coreUsed != "" {
				lw := w
				if jsonOutput {
					lw = cmd.ErrOrStderr() // the JSON stays one document
				}
				writeln(lw, coreVersionLine(coreUsed, "realm.json pins core", corePinned))
			}

			if jsonOutput {
				if err := writeJSON(w, res, explain); err != nil {
					return err
				}
				if !res.OK() {
					return fmt.Errorf("lint found %d error(s)", len(res.Errors()))
				}
				return nil
			}

			outputDiagnostics(w, res, explain)

			if !res.OK() {
				errs := res.Errors()
				cmd.SilenceUsage = true
				return fmt.Errorf("lint found %d error(s)", len(errs))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&crossRef, "cross-ref", false, "enable cross-file reference checks (directory mode)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output diagnostics as JSON")
	cmd.Flags().BoolVar(&strict, "strict", false, "treat warnings as errors")
	cmd.Flags().BoolVar(&core, "core", false, "the path is in the core realm: validate against its own _schema/")
	cmd.Flags().BoolVar(&explain, "explain", false, "explain what each diagnostic code means and how to fix it")
	cmd.Flags().StringVar(&schemaVersion, "schema-version", "v1", "entity schema version")
	cmd.Flags().StringVar(&coreVersion, "core-version", "", "core release whose schemas to lint against for this run, X.Y.Z or latest, instead of the realm.json pin; nothing is written")
	cmd.MarkFlagsMutuallyExclusive("core", "core-version")

	return cmd
}

// addRealmChecks adds to res the checks that need the Realm rather than one
// file, which realm validate runs through LintRealm: RL031 (standard notes
// resolve, NTE-016) and RL033 to RL041 and RL045 (the rules of a Standard
// Realm, or of a code Realm, meet their kind, each sub-realm by its own
// manifest). They run only when dir holds a realm.json that loads: a
// directory that isn't a Realm root has no Realm to judge by. keep selects the
// findings to report by the entity file they name, so that lint reports only
// on the files it read.
//
// The checks cover the Realm and the sub-realms it lists, as sub-realms nest
// one level only (RLM-012); realm validate reports a sub-realm that lists its
// own. The manifest is only parsed here, not validated, so a sub-realm listed
// twice is passed on once, and is checked and reported once.
func addRealmChecks(res *result.Result, dir string, keep func(path string) bool) {
	rf, err := entity.LoadRealm(filepath.Join(dir, "realm.json"))
	if err != nil {
		return
	}
	once := *rf
	once.SubRealms = nil
	for _, name := range rf.SubRealms {
		if !slices.Contains(once.SubRealms, name) {
			once.SubRealms = append(once.SubRealms, name)
		}
	}
	found := &result.Result{}
	rulelint.CheckRealmStandards(dir, &once, found)
	rulelint.CheckStandardRealm(dir, &once, found)
	for _, d := range found.Diagnostics {
		if keep(d.Path) {
			res.Add(d)
		}
	}
}

// realmLinterFactory builds the linter for the files of a Realm from the
// schemas it is validated against and its kind.
type realmLinterFactory func(schemaOpts []schema.Option, kind string) *rulelint.Linter

// lintDirPerFile walks a directory tree and lints each entity JSON file
// individually without cross-file checks. Skips underscore-prefixed
// directories (e.g. _schema/) and files, as well as realm.json.
//
// The files of each sub-realm of dir, at any depth, are linted with a linter
// of their own Realm: the schemas of its own core pin, or else of the nearest
// Realm above it that has one, so a sub-realm is checked against its pin and
// not also against dir's (RLM-014), as realm validate does; and its own kind,
// since each Realm's kind is its own manifest's (RLMMNFST-009).
func lintDirPerFile(ctx context.Context, linter *rulelint.Linter, dir string, schemaOpts []schema.Option, pin string,
	newLinter realmLinterFactory,
) *result.Result {
	res := &result.Result{}
	seen := 0
	root := filepath.Clean(dir)
	subLinters := make(map[string]*rulelint.Linter)
	if newLinter != nil {
		parent := realmLinting{linter: linter, schemaOpts: schemaOpts, pin: pin, kind: realmKindIn(dir)}
		collectSubRealmLinters(root, parent, newLinter, subLinters, 0)
	}

	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			res.Add(result.Diagnostic{
				Module:   "rule-lint",
				Code:     "RL000",
				Severity: result.Error,
				Message:  fmt.Sprintf("accessing path: %s", walkErr),
				Path:     path,
			})
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), "_") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".json" || strings.HasPrefix(d.Name(), "_") {
			return nil
		}
		if d.Name() == "realm.json" {
			return nil
		}

		seen++
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			res.Add(result.Diagnostic{
				Module:   "rule-lint",
				Code:     "RL000",
				Severity: result.Error,
				Message:  fmt.Sprintf("reading file: %s", readErr),
				Path:     path,
			})
			return nil
		}

		fileLinter := linter
		for d := filepath.Dir(path); d != root && d != "." && d != filepath.Dir(d); d = filepath.Dir(d) {
			if l := subLinters[d]; l != nil {
				fileLinter = l
				break
			}
		}
		fileRes := fileLinter.LintBytes(ctx, data)
		for _, diag := range fileRes.Diagnostics {
			if diag.Path == "" {
				diag.Path = path
			} else {
				diag.Path = path + ": " + diag.Path
			}
			res.Add(diag)
		}
		return nil
	})
	if err != nil {
		res.Add(result.Diagnostic{
			Module:   "rule-lint",
			Code:     "RL000",
			Severity: result.Error,
			Message:  fmt.Sprintf("walking directory: %s", err),
			Path:     dir,
		})
	}

	if seen == 0 {
		res.Add(result.Diagnostic{
			Module:   "rule-lint",
			Code:     "RL000",
			Severity: result.Error,
			Message:  fmt.Sprintf("no entity JSON files found in %s", dir),
			Path:     dir,
		})
	}

	return res
}

func outputText(w io.Writer, res *result.Result) {
	outputDiagnostics(w, res, false)
}

// outputDiagnostics prints diagnostics and a summary, explaining each code when
// explain is set.
func outputDiagnostics(w io.Writer, res *result.Result, explain bool) {
	p := newDiagnosticPrinter(w, explain)
	for i := range res.Diagnostics {
		p.print(&res.Diagnostics[i])
	}

	if p.errors == 0 && p.warnings == 0 {
		writeln(w, brandStyle.Render("No errors or warnings found"))
		return
	}

	writeln(w)
	summary := fmt.Sprintf("%d error(s), %d warning(s)", p.errors, p.warnings)
	if p.errors > 0 {
		writeln(w, brandStyle.Render(summary))
	} else {
		writeln(w, descStyle.Render(summary))
	}
}

// writeJSON writes diagnostics as a JSON array, with an explanation on each
// when explain is set. It does not inspect result severity — callers are
// responsible for returning an appropriate error.
func writeJSON(w io.Writer, res *result.Result, explain bool) error {
	data, err := json.MarshalIndent(explainDiagnostics(res.Diagnostics, explain), "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling diagnostics: %w", err)
	}
	if _, err := w.Write(append(printableJSON(data), '\n')); err != nil {
		return withExitCode(exitOutput, fmt.Errorf("writing JSON output: %w", err))
	}
	return nil
}

// maxSubRealmDepth bounds how deep collectSubRealmLinters follows sub_realms.
const maxSubRealmDepth = 32

// realmKindIn returns the kind declared by the manifest in dir, or "" for a
// code Realm and when there is no manifest that can be loaded.
func realmKindIn(dir string) string {
	rf, err := entity.LoadRealm(filepath.Join(dir, "realm.json"))
	if err != nil {
		return ""
	}
	return rf.Realm.Kind
}

// treeRealmIDs returns the IDs of the Realm tree holding the manifest in
// dir, for rulelint.WithRealmIDs: that of its top-level Realm, its parent
// for a sub-realm, and of each sub-realm it lists. It returns none when dir
// holds no manifest that can be loaded.
func treeRealmIDs(dir string) []string {
	rf, err := entity.LoadRealm(filepath.Join(dir, "realm.json"))
	if err != nil {
		return nil
	}
	if parent := entity.ParentRealm(dir, rf.Realm.ID); parent != nil {
		rf = parent
	}
	return rulelint.TreeRealmIDs(rf)
}

// corePinKey identifies the core pin of the manifest in dir, which selects
// its schemas: its dev.steerspec.core version and source, or "" when it has
// none or no manifest that can be loaded.
func corePinKey(dir string) string {
	rf, err := entity.LoadRealm(filepath.Join(dir, "realm.json"))
	if err != nil {
		return ""
	}
	if dep := corePin(rf); dep != nil {
		return dep.Version + " " + dep.Source
	}
	return ""
}

// realmLinting is how the files of one Realm are linted: its linter, the
// schemas and core pin it was built from, and its kind.
type realmLinting struct {
	linter     *rulelint.Linter
	schemaOpts []schema.Option
	pin, kind  string
}

// collectSubRealmLinters adds to out, by directory, the linter of each
// sub-realm the manifest in dir lists, and of theirs in turn. A sub-realm
// gets the schemas of its parent when the parent, or a realm above it,
// declares dev.steerspec.core: a sub-realm must not repeat that dependency
// (RLM-027, RM032), and strspc-manager lints it with the parent's schemas.
// When no realm above it declares core, a sub-realm that declares core itself
// gets the schemas of its own pin. Each gets its own kind. A sub-realm whose pin
// and kind match its parent's shares the parent's linter, so the same schemas
// aren't fetched twice. A name that isn't a plain directory name, or a
// manifest that can't be loaded, is skipped: realm validate reports it.
func collectSubRealmLinters(dir string, parent realmLinting, newLinter realmLinterFactory, out map[string]*rulelint.Linter, depth int) {
	if depth >= maxSubRealmDepth {
		return
	}
	rf, err := entity.LoadRealm(filepath.Join(dir, "realm.json"))
	if err != nil {
		return
	}
	for _, name := range rf.SubRealms {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			continue
		}
		subDir, err := subRealmDir(dir, name)
		if err != nil {
			continue // never read
		}
		m, err := entity.LoadRealm(filepath.Join(subDir, "realm.json"))
		if err != nil {
			continue
		}
		sub := parent
		sub.kind = m.Realm.Kind
		if dep := corePin(m); dep != nil && parent.pin == "" {
			if key := dep.Version + " " + dep.Source; key != parent.pin {
				sub.pin, sub.schemaOpts = key, schema.ForRealm(subDir)
			}
		}
		if sub.pin != parent.pin || sub.kind != parent.kind {
			sub.linter = newLinter(sub.schemaOpts, sub.kind)
		}
		out[subDir] = sub.linter
		collectSubRealmLinters(subDir, sub, newLinter, out, depth+1)
	}
}
