package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
)

func newRealmDepRemoveCmd() *cobra.Command {
	var dir string

	cmd := &cobra.Command{
		Use:   "remove <realm_id>",
		Short: "Remove a dependency from a Realm",
		Long: "Remove the dependency declared for <realm_id> from realm.json.\n\n" +
			"A dependency a Standard Reference of the Realm tree still links to (its realm) is kept,\n" +
			"unless another Realm of the tree declares it too: the references would name no dependency\n" +
			"(STDREF-017). Remove them, or clear their realm, first.\n\n" +
			"A top-level Realm other than " + coreRealmID + " keeps its dependency on " + coreRealmID + "\n" +
			"(RLM-031, RM034): change it with strspc realm dep upgrade " + coreRealmID + " --to <version>.\n" +
			"When realm dep upgrade can't move the source (anything but a github:// source on a release tag),\n" +
			"use strspc realm dep add " + coreRealmID + "@<version>=<source> --replace.\n" +
			"A sub-realm inherits its parent's dependencies, so it may drop its own.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			realmID := args[0]

			// Not checked against the realm ID grammar: an entry that doesn't fit
			// it must still be removable. It only has to match one exactly.
			if err := rejectControlChars("realm ID", realmID); err != nil {
				return err
			}

			realmPath, checkErr := checkRealmJSON(dir)
			if checkErr != nil {
				return checkErr
			}
			if err := checkDepUnlinked(dir, realmID); err != nil {
				return err
			}

			err := loadModifyWriteRealm(cmd.Context(), realmPath, func(rf *entity.RealmFile) error {
				filtered := make([]entity.RealmDep, 0, len(rf.Dependencies))
				found := false
				for _, d := range rf.Dependencies {
					if d.RealmID == realmID {
						found = true
						continue
					}
					filtered = append(filtered, d)
				}
				if !found {
					return fmt.Errorf("dependency %q not found", realmID)
				}
				if err := refuseCoreRemoval(dir, rf, filtered); err != nil {
					return err
				}
				rf.Dependencies = filtered
				return nil
			})
			if err != nil {
				return err
			}

			w := cmd.OutOrStdout()
			writeln(w, brandStyle.Render(fmt.Sprintf("Removed dependency %s", realmID)))

			return nil
		},
	}

	cmd.Flags().StringVar(&dir, "dir", "./rules", "realm directory")

	return cmd
}

// refuseCoreRemoval returns an error when rf's dependencies would become
// deps, rf is a top-level Realm other than core, and deps no longer hold
// core: the Realm would fail realm validate (RLM-031, RM034). Core itself and a
// sub-realm, which inherits its parent's dependencies (RLM-014), are exempt,
// as RM034 exempts them.
func refuseCoreRemoval(dir string, rf *entity.RealmFile, deps []entity.RealmDep) error {
	if rf.Realm.ID == coreRealmID || !rf.DependsOn(coreRealmID) || entity.ParentRealm(dir, rf.Realm.ID) != nil {
		return nil
	}
	for _, d := range deps {
		if d.RealmID == coreRealmID {
			return nil
		}
	}
	return fmt.Errorf("realm %s is a top-level realm and must keep its dependency on %s (RLM-031, RM034): %s",
		printableRealmID(rf.Realm.ID), coreRealmID, coreChangeRemedy(dir, rf))
}

// coreChangeRemedy tells how to change the core dependency of rf, in dir,
// without dropping it: realm dep upgrade for a source it moves, else realm dep
// add --replace, which swaps the entry in one write.
func coreChangeRemedy(dir string, rf *entity.RealmFile) string {
	quoted := coverageCell(shellQuote(dir))
	for _, d := range rf.Dependencies {
		if d.RealmID == coreRealmID && !depUpgradable(d.Source) {
			spec := coreRealmID + "@<version>"
			if d.Source != "" {
				spec += "=" + d.Source
			}
			return fmt.Sprintf("to change it, run `strspc realm dep add %s --replace --dir %s`", coverageCell(shellQuote(spec)), quoted)
		}
	}
	return fmt.Sprintf("to change its version, run `strspc realm dep upgrade %s --to <version> --dir %s`", coreRealmID, quoted)
}
