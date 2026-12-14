package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"

	"github.com/spf13/cobra"
)

// defaultCoreSource is the global rule source written by `strspc init`.
// Bumped on every strspc-rules release so fresh projects pin the current core realm.
const defaultCoreSource = "github://SteerSpec/strspc-rules@v1.32.0/rules/core"

// readmeURL is the README link the CLI prints; like every URL it prints, the
// link check fetches it (CFG-003).
const readmeURL = "https://github.com/SteerSpec/strspc-CLI#readme"

// maxGitignoreSize bounds the .gitignore init reads before appending to it.
const maxGitignoreSize = 1 << 20

// initProviders lists the evaluator providers `strspc init --provider` accepts:
// the configurable ones, and null, which writes a YAML null.
var initProviders = append(availableProviderNames(), "null")

// defaultConfigTemplate is the config.yaml written by `strspc init`. It satisfies
// core rule SPCFG-004 (at least one rule source) out of the box. The slots
// are the core source, the evaluator provider, the comment on it (what the
// provider needs), the model line and fail_on: see renderConfig.
const defaultConfigTemplate = `# SteerSpec configuration
# Reference: ` + readmeURL + `

# Rule sources — where to fetch rules from
rules:
  # Core rules from the SteerSpec specification
  - source: %[1]s
    scope: global

  # Local rules (uncomment after strspc realm init). global applies them to
  # the whole project; local would limit them to files under ./rules/.
  # - source: ./rules/
  #   scope: global

# AI evaluator settings
evaluator:
  provider: %[2]s          # %[3]s
%[4]s  # effort: medium             # low | medium | high | xhigh | max

# Local cache settings
cache:
  ttl: 24h                # how long cached evaluations stay valid

# Which rule states cause a failure (state codes: D, A, P, I, R, T)
%[5]s
# Which rule states are sent to the AI evaluator (default: D, P, I)
# evaluate_on: [D, P, I]
`

// renderDefaultConfig returns the config.yaml content for the given provider.
func renderDefaultConfig(provider string) string {
	return renderConfig(defaultCoreSource, provider)
}

// failOnBlock is the fail_on of a config with an evaluator.
const failOnBlock = `fail_on:
  - I                     # Implemented rules block merges when violated
  # - P                   # uncomment to also enforce Published rules
`

// failOnBlockNoEvaluator is the fail_on of a config without one, left
// commented out: a fail_on needs an evaluator (SPCFGFAIL-004).
const failOnBlockNoEvaluator = `# A fail_on needs an evaluator (SPCFGFAIL-004): set evaluator.provider first.
# fail_on:
#   - I                   # Implemented rules block merges when violated
`

// renderConfig fills defaultConfigTemplate with source and provider. With an
// evaluator, the comments name what the provider needs and its default
// model. Without one (null, written as a YAML null, or static-only), they
// say so and name what the default provider needs instead, with no model,
// and fail_on is left commented out (SPCFGFAIL-004).
func renderConfig(source, provider string) string {
	if !providers.HasEvaluator(flagProviderName(provider)) {
		def := lookupEvalProvider(defaultEvalProvider)
		comment := fmt.Sprintf("no AI evaluation (SPCFG-014); set %s, which requires %s, to evaluate", def.name, def.keyEnv)
		return fmt.Sprintf(defaultConfigTemplate, source, provider, comment, "", failOnBlockNoEvaluator)
	}
	p := lookupEvalProvider(provider)
	needs := "needs no API key"
	if p.keyEnv != "" {
		needs = "requires " + p.keyEnv
	}
	comment := needs + "; static-only or a bare null skips AI evaluation"
	model := fmt.Sprintf("  # model: %s    # model override (the default)\n", p.defaultModel)
	return fmt.Sprintf(defaultConfigTemplate, source, provider, comment, model, failOnBlock)
}

// strspcGitignore keeps cache artifacts out of version control.
const strspcGitignore = "cache.db\ncache/\n"

func newInitCmd() *cobra.Command {
	var (
		force    bool
		provider string
	)

	cmd := &cobra.Command{
		Use:   "init [path]",
		Short: "Initialize SteerSpec in a project",
		Long: `Bootstrap a .strspc/ directory with a default config.yaml for rule evaluation.

The generated config declares the SteerSpec core rules as a global source,
enables the ` + defaultEvalProvider + ` evaluator and fails on violated Implemented rules.

Examples:
  strspc init
  strspc init --provider null ./my-project   # offline: static checks only, no fail_on`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			targetDir := "."
			if len(args) > 0 {
				targetDir = args[0]
			}

			provider = strings.ToLower(strings.TrimSpace(provider))
			if !slices.Contains(initProviders, provider) {
				return fmt.Errorf("unknown provider %q: must be one of %s", provider, strings.Join(initProviders, ", "))
			}

			strspcDir := filepath.Join(targetDir, ".strspc")

			if !force {
				if _, err := os.Lstat(strspcDir); err == nil {
					return fmt.Errorf(".strspc/ already exists in %s — use --force to overwrite", targetDir)
				}
			}

			if err := writeInitFiles(targetDir, provider, force); err != nil {
				return err
			}

			if err := appendGitignore(targetDir); err != nil {
				writeWarning(cmd.ErrOrStderr(), "could not update .gitignore: %v", err)
			}

			w := cmd.OutOrStdout()
			writeln(w, brandStyle.Render(fmt.Sprintf("Initialized SteerSpec in %s", strspcDir)))
			writeln(w)
			writeln(w, descStyle.Render("Next steps:"))
			writeln(w, cmdStyle.Render("  1.")+descStyle.Render(" Review .strspc/config.yaml (rule sources, evaluator provider)"))
			writeln(w, cmdStyle.Render("  2.")+descStyle.Render(" Run structural checks (fetches the core rules on first run): ")+cmdStyle.Render("strspc check --static-only"))
			// The path that shows a rule enforced without an API key (#376).
			writeln(w, cmdStyle.Render("  3.")+descStyle.Render(" Author a local rule: ")+cmdStyle.Render("strspc realm init --id <realm-id> --title <title>"))
			writeln(w, cmdStyle.Render("  4.")+descStyle.Render(" See it enforced, no API key needed: follow the next steps to ")+
				cmdStyle.Render("strspc rule promote")+descStyle.Render(" and ")+cmdStyle.Render("strspc diff")+
				descStyle.Render(", listed in ")+cmdStyle.Render("strspc --help"))
			writeln(w)
			writeln(w, descStyle.Render("Using an AI agent? Give it the strspc workflow: ")+cmdStyle.Render("strspc skill --install"))
			writeln(w, descStyle.Render("Reference: "+readmeURL))

			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing configuration")
	cmd.Flags().StringVar(&provider, "provider", defaultEvalProvider, "evaluator provider to write: "+providerChoices()+" (null = static checks only)"+experimentalNote())

	return cmd
}

// writeInitFiles writes .strspc/config.yaml and .strspc/.gitignore under
// targetDir the way ci init and skill write theirs: targetDir is followed
// like any path the user typed, but nothing below it is written through a
// symbolic link (checkCIDest), and every write goes through an os.Root
// (writeCIFile), so the files are replaced only with --force.
func writeInitFiles(targetDir, provider string, force bool) error {
	files := []struct{ rel, content, name string }{
		{filepath.Join(".strspc", "config.yaml"), renderDefaultConfig(provider), "config.yaml"},
		{filepath.Join(".strspc", ".gitignore"), strspcGitignore, ".strspc/.gitignore"},
	}
	if fi, err := os.Lstat(filepath.Join(targetDir, ".strspc")); err == nil && fi.Mode().Type() == 0 {
		return fmt.Errorf("creating .strspc/: %s is a file", filepath.Join(targetDir, ".strspc"))
	}
	for _, f := range files {
		// Without --force, a file there now was not there when the
		// command looked for .strspc/: it is refused, not replaced.
		if err := checkCIDest(targetDir, f.rel, force); err != nil {
			return fmt.Errorf("writing %s: %w", f.name, err)
		}
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", targetDir, err)
	}
	root, err := os.OpenRoot(targetDir)
	if err != nil {
		return fmt.Errorf("opening %s: %w", targetDir, err)
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(".strspc", 0o755); err != nil {
		return fmt.Errorf("creating .strspc/: %w", err)
	}
	for _, f := range files {
		// --force replaces what is there; without it each file is created
		// exclusively, so one made since the checks above is refused.
		if err := writeCIFile(root, f.rel, f.content, force); err != nil {
			return fmt.Errorf("writing %s: %w", f.name, err)
		}
	}
	return nil
}

// appendGitignore adds .strspc/cache.db to .gitignore if the file exists
// and doesn't already contain the entry. Returns nil if .gitignore doesn't
// exist (nothing to do) or if the entry was added successfully. Like the
// files of .strspc/, it is reached through an os.Root and never through a
// symbolic link, and it must be a regular file; it is read and appended to
// through one handle.
func appendGitignore(dir string) error {
	if fi, err := os.Lstat(filepath.Join(dir, ".gitignore")); os.IsNotExist(err) {
		return nil // no .gitignore — nothing to do
	} else if err != nil {
		return fmt.Errorf("looking at .gitignore: %w", err)
	} else if isLinkEntry(filepath.Join(dir, ".gitignore"), fi.Mode(), os.Readlink) {
		return fmt.Errorf("opening .gitignore: %s is a symlink — refusing to write through it", filepath.Join(dir, ".gitignore"))
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("opening %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()

	f, err := root.OpenFile(".gitignore", os.O_RDWR|os.O_APPEND|openNoBlock, 0o644)
	if err != nil {
		return fmt.Errorf("opening .gitignore: %w", err)
	}
	defer func() { _ = f.Close() }()
	// The Lstat above may be stale: the opened handle itself must be the
	// regular file at .gitignore (openedIsPath).
	if err := openedIsPath(root, ".gitignore", f); err != nil {
		return fmt.Errorf("opening .gitignore: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxGitignoreSize+1))
	if err != nil {
		return fmt.Errorf("reading .gitignore: %w", err)
	}
	if len(data) > maxGitignoreSize {
		return fmt.Errorf("reading .gitignore: larger than %d bytes", maxGitignoreSize)
	}

	entry := ".strspc/cache.db"
	if strings.Contains(string(data), entry) {
		return nil // already present
	}

	// Ensure we start on a new line.
	if len(data) > 0 && data[len(data)-1] != '\n' {
		if _, err := f.WriteString("\n"); err != nil {
			return fmt.Errorf("writing to .gitignore: %w", err)
		}
	}
	if _, err := f.WriteString(entry + "\n"); err != nil {
		return fmt.Errorf("writing to .gitignore: %w", err)
	}
	return nil
}
