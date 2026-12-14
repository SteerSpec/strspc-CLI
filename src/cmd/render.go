package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/render"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// rendererFactory builds the renderer for one entity file, applying the
// rule_identifier_format of the realm that owns it.
type rendererFactory func(entityPath string, ef *entity.File) (render.Renderer, error)

// rendererKey identifies a renderer: its rule ID format and the realm whose
// inheritance chains it holds (EUIDs are unique within a realm only).
type rendererKey struct {
	format render.RuleIDFormatter
	realm  string
}

func newRenderCmd() *cobra.Command {
	var (
		outputDir     string
		format        string
		templatePath  string
		schemaVersion string
		jsonOutput    bool
	)

	cmd := &cobra.Command{
		Use:           "render [path]",
		Short:         "Render entity JSON to Markdown or JSON",
		Long:          "Convert SteerSpec entity JSON files to Markdown or normalized JSON. Accepts a single file or a directory.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if jsonOutput && (cmd.Flags().Changed("format") || templatePath != "") {
				return fmt.Errorf("--json cannot be combined with --format or --template")
			}

			inputPath := args[0]
			info, err := os.Stat(inputPath)
			if err != nil {
				return fmt.Errorf("accessing %s: %w", inputPath, err)
			}

			chains := newChainResolver(cmd.Context(), cmd.ErrOrStderr())

			if jsonOutput {
				if info.IsDir() {
					return renderDirectoryJSON(cmd, chains, inputPath, outputDir, schemaVersion)
				}
				return renderFileJSON(cmd, chains, inputPath, outputDir, schemaVersion)
			}

			var opts []render.Option
			if templatePath != "" {
				opts = append(opts, render.WithTemplate(templatePath))
			}

			// Fail fast on a bad format/template before touching any file.
			if _, err := render.New(render.Format(format), opts...); err != nil {
				return err
			}

			resolver := newRuleIDFormatResolver()
			// One renderer per distinct format and inheriting realm, so the
			// template is read and parsed once for each rather than once per
			// file.
			renderers := map[rendererKey]render.Renderer{}
			newRenderer := func(entityPath string, ef *entity.File) (render.Renderer, error) {
				f, err := resolver.formatterFor(entityPath)
				if err != nil {
					return nil, err
				}
				realm, realmChains, err := chains.chainsFor(entityPath, ef)
				if err != nil {
					return nil, err
				}
				key := rendererKey{format: f, realm: realm}
				if r, ok := renderers[key]; ok {
					return r, nil
				}
				fileOpts := append(append([]render.Option{}, opts...), render.WithRuleIDFormatter(f))
				if realmChains != nil {
					fileOpts = append(fileOpts, render.WithInheritance(realmChains))
				}
				r, err := render.New(render.Format(format), fileOpts...)
				if err != nil {
					return nil, err
				}
				renderers[key] = r
				return r, nil
			}

			if info.IsDir() {
				return renderDirectory(cmd, newRenderer, inputPath, outputDir, schemaVersion)
			}
			return renderFile(cmd, newRenderer, inputPath, outputDir, schemaVersion)
		},
	}

	cmd.Flags().StringVarP(&outputDir, "output", "o", "", "output directory (default: stdout for single file, alongside source for directory)")
	cmd.Flags().StringVar(&format, "format", "markdown", "output format")
	cmd.Flags().StringVar(&templatePath, "template", "", "custom Go template file")
	cmd.Flags().StringVar(&schemaVersion, "schema-version", "v1", "entity schema version to validate against")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output normalized entity JSON")

	return cmd
}

func renderFile(cmd *cobra.Command, newRenderer rendererFactory, path, outputDir, schemaVersion string) error {
	ef, err := entity.Load(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	if err := schema.ValidateFileSchema(ef, schemaVersion); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	r, err := newRenderer(path, ef)
	if err != nil {
		return err
	}

	if outputDir == "" {
		return r.Render(cmd.OutOrStdout(), ef)
	}

	var buf bytes.Buffer
	if err := r.Render(&buf, ef); err != nil {
		return err
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return writeRenderOutput(outputDir, base+".md", buf.Bytes())
}

// writeRenderOutput writes data to rel below outputDir, the directory
// render --output is given (or, for a directory rendered in place, the input
// directory). The output may live anywhere, so that directory itself is
// followed like any path typed on the command line; what lies below it is
// written as init and ci init write theirs (writeBelowDir): a file there is
// replaced, as render always regenerates its output, but never through a
// symbolic link, and no directory on the way may be one.
func writeRenderOutput(outputDir, rel string, data []byte) error {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("creating output directory: %w", err)
	}
	return writeBelowDir(outputDir, rel, data, filepath.Join(outputDir, rel))
}

func renderDirectory(cmd *cobra.Command, newRenderer rendererFactory, dir, outputDir, schemaVersion string) error {
	errW := cmd.ErrOrStderr()
	seen := 0
	rendered := 0

	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Skip underscore-prefixed directories (e.g. _schema/)
			if strings.HasPrefix(d.Name(), "_") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".json" {
			return nil
		}
		// Skip JSON files starting with _
		if strings.HasPrefix(d.Name(), "_") {
			return nil
		}

		seen++

		ef, loadErr := entity.Load(path)
		if loadErr != nil {
			writeWarning(errW, "skipping %s: %v", path, loadErr)
			return nil
		}

		if valErr := schema.ValidateFileSchema(ef, schemaVersion); valErr != nil {
			if errors.Is(valErr, schema.ErrNotEntity) {
				// Not an entity file (e.g. realm.json) — skip silently.
				seen--
				return nil
			}
			writeWarning(errW, "skipping %s: %v", path, valErr)
			return nil
		}

		// Preserve relative directory structure under outputDir to avoid
		// filename collisions when the input tree has subdirectories.
		relPath, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return fmt.Errorf("computing relative path: %w", relErr)
		}

		// Below --output, or next to the input file in the directory given.
		outRoot := outputDir
		if outRoot == "" {
			outRoot = dir
		}
		base := strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
		outRel := filepath.Join(filepath.Dir(relPath), base+".md")

		r, rErr := newRenderer(path, ef)
		if rErr != nil {
			return fmt.Errorf("%s: %w", path, rErr)
		}

		var buf bytes.Buffer
		if renderErr := r.Render(&buf, ef); renderErr != nil {
			return fmt.Errorf("rendering %s: %w", path, renderErr)
		}
		if writeErr := writeRenderOutput(outRoot, outRel, buf.Bytes()); writeErr != nil {
			return writeErr
		}

		rendered++
		return nil
	})
	if err != nil {
		return err
	}

	if seen == 0 {
		return fmt.Errorf("no entity JSON files found in %s", dir)
	}
	if rendered == 0 {
		return fmt.Errorf("all %d entity JSON file(s) in %s were skipped (see warnings above)", seen, dir)
	}

	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Rendered %d of %d file(s)\n", rendered, seen)
	return nil
}

// marshalRendered returns the normalized JSON of ef, followed by the rules
// it inherits when an inheritance chain resolved, even if it has none yet.
func marshalRendered(chains *chainResolver, path string, ef *entity.File) ([]byte, error) {
	_, realmChains, err := chains.chainsFor(path, ef)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(struct {
		*entity.File
		Inherited []inheritedRule `json:"inherited,omitzero"`
	}{File: ef, Inherited: inheritedRows(ef, realmChains)}, "", "  ")
}

func renderFileJSON(cmd *cobra.Command, chains *chainResolver, path, outputDir, schemaVersion string) error {
	ef, err := entity.Load(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	if err := schema.ValidateFileSchema(ef, schemaVersion); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	data, err := marshalRendered(chains, path, ef)
	if err != nil {
		return fmt.Errorf("marshaling JSON: %w", err)
	}

	if outputDir == "" {
		if _, err := cmd.OutOrStdout().Write(append(printableJSON(data), '\n')); err != nil {
			return withExitCode(exitOutput, fmt.Errorf("writing JSON output: %w", err))
		}
		return nil
	}

	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return writeRenderOutput(outputDir, base+".json", append(data, '\n'))
}

func renderDirectoryJSON(cmd *cobra.Command, chains *chainResolver, dir, outputDir, schemaVersion string) error {
	if outputDir == "" {
		return fmt.Errorf("--json with directory input requires -o/--output to avoid overwriting source files")
	}

	// Prevent writing JSON output into the input directory tree, judged on
	// the physical directories: an output reached through a link into the
	// input is inside it too.
	physDir, err := physicalPath(dir)
	if err != nil {
		return fmt.Errorf("resolving input directory path: %w", err)
	}
	physOut, err := physicalPath(outputDir)
	if err != nil {
		return fmt.Errorf("resolving output directory path: %w", err)
	}
	if rel, err := filepath.Rel(physDir, physOut); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return fmt.Errorf("--json output directory %q must not be inside input directory %q", outputDir, dir)
	}

	errW := cmd.ErrOrStderr()
	seen := 0
	rendered := 0

	err = filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), "_") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".json" {
			return nil
		}
		if strings.HasPrefix(d.Name(), "_") {
			return nil
		}

		seen++

		ef, loadErr := entity.Load(path)
		if loadErr != nil {
			writeWarning(errW, "skipping %s: %v", path, loadErr)
			return nil
		}

		if valErr := schema.ValidateFileSchema(ef, schemaVersion); valErr != nil {
			if errors.Is(valErr, schema.ErrNotEntity) {
				seen--
				return nil
			}
			writeWarning(errW, "skipping %s: %v", path, valErr)
			return nil
		}

		data, marshalErr := marshalRendered(chains, path, ef)
		if marshalErr != nil {
			return fmt.Errorf("marshaling %s: %w", path, marshalErr)
		}

		relPath, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return fmt.Errorf("computing relative path: %w", relErr)
		}

		base := strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
		outRel := filepath.Join(filepath.Dir(relPath), base+".json")
		if writeErr := writeRenderOutput(outputDir, outRel, append(data, '\n')); writeErr != nil {
			return writeErr
		}

		rendered++
		return nil
	})
	if err != nil {
		return err
	}

	if seen == 0 {
		return fmt.Errorf("no entity JSON files found in %s", dir)
	}
	if rendered == 0 {
		return fmt.Errorf("all %d entity JSON file(s) in %s were skipped (see warnings above)", seen, dir)
	}

	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Rendered %d of %d file(s)\n", rendered, seen)
	return nil
}
