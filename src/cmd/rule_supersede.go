package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/entityops"
)

func newRuleSupersedeCmd() *cobra.Command {
	var (
		body      string
		addedBy   string
		dir       string
		overrides string
		jsonOut   bool
	)

	cmd := &cobra.Command{
		Use:   "supersede <rule_id>",
		Short: "Create a rule that supersedes an existing one",
		Long: `Create a new draft rule that supersedes an existing rule: one that is Published,
Implemented or Retired, or, in a Standard Realm, only one that is Published. The
original rule is not modified: retire it separately, or, in a Standard Realm,
promote the new rule, which terminates it (STDRLM-013).

When the superseded rule overrides an inherited rule, pass the same
--overrides to keep the override in force (RUL-011); otherwise it lapses.
A rule of a Standard Realm declares no overrides (STDRLM-022).

In a Standard Realm, only a Published rule can be superseded (STDRLM-017), and
the new rule keeps the clause and profiles of the rule it supersedes
(STDRLM-012). In any other Realm it has neither (RUL-017), so
superseding a code Realm's rule that carries them drops them from the new rule.
The Realm is the one whose realm.json is nearest above the entity file, so an
entity in a sub-realm uses that sub-realm's own manifest.

Examples:
  strspc rule supersede MYE-001 --body "Updated requirement MUST..." --added-by github:alice
  strspc rule supersede MYE-001 --body "New rule" --added-by github:bob --json
  strspc rule supersede SAVACCT-003 --body "..." --added-by github:alice --overrides dev.globalbank.core:ACCT-005`,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			ruleID := args[0]

			if body == "" {
				return fmt.Errorf("--body is required")
			}
			// entityops refuses a value that isn't a rule ID, and any value
			// in a Standard Realm (STDRLM-022).
			overridesID := strings.TrimSpace(overrides)

			entityID, err := entityIDFromRuleID(ruleID)
			if err != nil {
				return err
			}

			target, err := resolveEntityTarget(dir, entityID)
			if err != nil {
				return err
			}
			addedBy, addedBySource, err := resolveAddedBy(addedBy, cmd.Flags().Changed("added-by"), target, dir)
			if err != nil {
				return err
			}
			// The Realm holding the entity decides whether the clause and
			// profiles carry over: a sub-realm's own manifest, not its parent's.
			realm, err := realmManifestOf(target.path, dir)
			if err != nil {
				return fmt.Errorf("finding the Realm of %s: %w", target.path, err)
			}

			var newRuleID, lapsed, clause string
			var oldVersion, version string
			var profiles []string

			err = modifyEntity(cmd.Context(), target, func(f *entity.File) error {
				oldVersion = f.RuleSet.Version
				for i := range f.Rules {
					r := &f.Rules[i]
					if r.ID == ruleID && r.Overrides != nil && *r.Overrides != overridesID {
						lapsed = *r.Overrides
					}
				}
				var supersedeErr error
				newRuleID, supersedeErr = entityops.SupersedeRuleWith(f, ruleID, body, addedBy, entityops.SupersedeOptions{Realm: realm, Overrides: overridesID})
				if supersedeErr != nil {
					return supersedeErr
				}
				version = f.RuleSet.Version
				for i := range f.Rules {
					if r := &f.Rules[i]; r.ID == newRuleID {
						clause, profiles = r.Clause, r.Profiles
					}
				}
				return nil
			})
			if err != nil {
				return err
			}

			w := cmd.OutOrStdout()

			if jsonOut {
				out := map[string]any{
					"rule_id":     newRuleID,
					"state":       entity.StateDraft,
					"revision":    0,
					"supersedes":  ruleID,
					"version":     version,
					"old_version": oldVersion,
					"added_by":    addedBy,
				}
				if overridesID != "" {
					out["overrides"] = overridesID
				}
				if lapsed != "" {
					out["lapsed_overrides"] = lapsed
				}
				addStandardFields(out, clause, profiles)
				return writeJSONOutput(w, out)
			}

			writeln(w, brandStyle.Render(fmt.Sprintf("Created rule %s (Draft) — supersedes %s", newRuleID, ruleID)))
			if overridesID != "" {
				writeln(w, descStyle.Render("  Overrides: "+overridesID))
			}
			if lapsed != "" {
				writeln(w, descStyle.Render(fmt.Sprintf("  Note: %s overrides %s; the override lapses unless restated with --overrides %s (RUL-011)", ruleID, lapsed, lapsed)))
			}
			writeStandardFields(w, clause, profiles)
			writeln(w, descStyle.Render(fmt.Sprintf("  Entity version: %s → %s", oldVersion, version)))
			writeAddedBySource(w, addedBy, addedBySource)

			return nil
		},
	}

	cmd.Flags().StringVar(&body, "body", "", "new rule statement text (required)")
	cmd.Flags().StringVar(&addedBy, "added-by", "", "contributor identifier such as github:<login>; must name a contributor when the realm lists any. Defaults to $STRSPC_ADDED_BY, then to the contributor whose email is your git user.email")
	cmd.Flags().StringVar(&dir, "dir", "./rules", "realm directory")
	cmd.Flags().StringVar(&overrides, "overrides", "", "inherited rule the new rule replaces for the entity: <EUID>-NNN or <realm-id>:<EUID>-NNN")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")

	return cmd
}
