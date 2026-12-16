package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
)

func newRealmDepAddCmd() *cobra.Command {
	var (
		dir     string
		source  string
		replace bool
	)

	cmd := &cobra.Command{
		Use:   "add <realm_id>@<version>[=<source>]",
		Short: "Add a dependency to a Realm",
		Long: "Add a dependency to realm.json. Format: <realm_id>@<version>[=<source>]. Source can also be specified via --source.\n\n" +
			"A dependency already declared for <realm_id> is refused unless --replace is given: --replace\n" +
			"swaps its version and source for the new ones in a single write, so the Realm never lacks it.\n" +
			"When realm dep upgrade can't move the source (anything but a github:// source on a release\n" +
			"tag, such as a local ../core), use --replace to re-pin a core dependency. --replace needs an\n" +
			"existing dependency for <realm_id>.\n\n" +
			"A local source is a path relative to the Realm, written with /. It must resolve inside the\n" +
			"innermost git repository holding the Realm; outside any repository, inside the directory check\n" +
			"runs in, or the Realm's own directory for the realm commands. A Realm in a submodule or\n" +
			"another nested repository can't use a sibling in the outer one.\n" +
			"Commands that read dependencies refuse one that doesn't.\n\n" +
			"Examples:\n" +
			"  strspc realm dep add com.acme.shared@1.0.0=../shared\n" +
			"  strspc realm dep add " + coreRealmID + "@1.73.0=../core --replace --dir rules",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			dep, err := parseDependency(args[0])
			if err != nil {
				return err
			}

			if source != "" {
				if dep.Source != "" && dep.Source != source {
					return fmt.Errorf("conflicting sources: inline source %q and --source %q; please specify only one", dep.Source, source)
				}
				if err := rejectControlChars("source", source); err != nil {
					return err
				}
				dep.Source = source
			}

			realmPath, checkErr := checkRealmJSON(dir)
			if checkErr != nil {
				return checkErr
			}

			err = loadAndWriteRealm(cmd.Context(), realmPath, func(deps []entity.RealmDep) ([]entity.RealmDep, error) {
				for i, d := range deps {
					if d.RealmID != dep.RealmID {
						continue
					}
					if !replace {
						return nil, fmt.Errorf("dependency %q already exists (version %q): pass --replace to change it in place", dep.RealmID, d.Version)
					}
					deps[i] = dep
					return deps, nil
				}
				if replace {
					return nil, fmt.Errorf("--replace: no dependency %q to replace; add it without --replace", dep.RealmID)
				}
				return append(deps, dep), nil
			})
			if err != nil {
				return err
			}

			w := cmd.OutOrStdout()
			verb := "Added"
			if replace {
				verb = "Replaced"
			}
			msg := fmt.Sprintf("%s dependency %s@%s", verb, dep.RealmID, dep.Version)
			if dep.Source != "" {
				msg += fmt.Sprintf(" (source: %s)", dep.Source)
			}
			writeln(w, brandStyle.Render(msg))

			return nil
		},
	}

	cmd.Flags().StringVar(&dir, "dir", "./rules", "realm directory")
	cmd.Flags().StringVar(&source, "source", "", "dependency source URI")
	cmd.Flags().BoolVar(&replace, "replace", false, "replace the dependency already declared for the realm ID, in one write")

	return cmd
}
