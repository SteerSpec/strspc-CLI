package cmd

import (
	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/entityops"
)

func newRuleTerminateCmd() *cobra.Command {
	var (
		dir     string
		jsonOut bool
	)

	cmd := &cobra.Command{
		Use:   "terminate <rule_id>",
		Short: "Terminate a superseded Published rule or a Retired rule",
		Long: `Move a rule to Terminated: Published → Terminated or Retired → Terminated.

A Published rule's text can't change, so a wrong text is fixed by a rule that
supersedes it ("strspc rule supersede"). The old rule may be terminated in or
after the change in which a rule of the same entity that supersedes it enters
Published (RULST-012). It is refused while no superseding rule is Published or
later. An Implemented rule is retired first ("strspc rule retire").

In a Standard Realm (kind "standard" in the manifest of the Realm holding the
entity), a Published rule may be terminated with no successor: its rules never
become Implemented (STDRLM-010), so it could not end otherwise.

Examples:
  strspc rule terminate SYNCOP-008
  strspc rule terminate SYNCOP-008 --json`,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRuleTransition(cmd.Context(), cmd.OutOrStdout(), dir, args[0], "terminating", jsonOut,
				func(f *entity.File, ruleID string, realm func() (*entity.RealmMeta, error)) error {
					// Only a Published rule's termination depends on the
					// Realm's kind; any other goes as it always did. For a
					// Published one, a manifest that can't be read refuses the
					// change: it is never taken for a Standard Realm's (fail
					// closed).
					var meta *entity.RealmMeta
					if r := findRule(f, ruleID); r != nil && r.State == entity.StatePublished {
						var err error
						if meta, err = realm(); err != nil {
							return err
						}
					}
					return entityops.TerminateRuleWith(f, ruleID, entityops.TerminateOptions{Realm: meta})
				})
		},
	}

	cmd.Flags().StringVar(&dir, "dir", "./rules", "realm directory")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")

	return cmd
}
