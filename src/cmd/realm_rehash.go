package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
)

// realmRehashChange records one realm.json whose manifest hash was added or
// rewritten.
type realmRehashChange struct {
	Realm string `json:"realm"`
	Path  string `json:"path"`
	// OldHash is the hash the manifest declared, or null when it had none.
	OldHash *string `json:"old_hash"`
	NewHash string  `json:"new_hash"`
}

// realmRehashResult is the JSON output of `strspc realm rehash`.
type realmRehashResult struct {
	Updated   []realmRehashChange `json:"updated"`
	Unchanged int                 `json:"unchanged"`
	// Links lists the realm.json files and sub-realm directories that are
	// symbolic links. The walk doesn't follow them, and nothing outside --dir
	// is ever written.
	Links []string `json:"links"`
}

// isSubRealmName reports whether name, from a manifest's sub_realms, names a
// directory directly below the manifest's, so a walk over sub-realms stays
// inside --dir. It accepts what realm validate accepts (RM008): neither slash
// is allowed, on any OS, so a backslash is no separator on Unix only.
func isSubRealmName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.IsLocal(name) && !strings.ContainsAny(name, `/\`)
}

// walkRealmTree calls visit with the realm.json in the directory rel of root,
// then with that of each sub-realm it lists, recursively. top is the directory
// root was opened at, for the paths reported. visit gets the manifest's path
// relative to root, the path to report and the bytes read, and returns the
// parsed manifest, whose sub_realms the walk follows.
//
// Every manifest read and write goes through root, so it resolves inside the
// tree even when a directory is swapped for a link while the walk runs: the
// access then fails. A realm.json or a sub-realm directory that is a link is
// added to links and not followed. visited holds the directories entered, so
// one swapped for a link to another directory of the tree is skipped rather
// than walked again, and the walk can't loop.
func walkRealmTree(root *os.Root, top, rel string, links *[]string, visited *[]os.FileInfo,
	visit func(manifest, path string, data []byte) (*entity.RealmFile, error),
) error {
	here, err := root.Stat(rel)
	if err != nil {
		return fmt.Errorf("reading %s: %w", filepath.Join(top, rel), err)
	}
	for _, v := range *visited {
		if os.SameFile(v, here) {
			return nil
		}
	}
	*visited = append(*visited, here)

	dir := filepath.Join(top, rel)
	manifest := filepath.Join(rel, "realm.json")
	path := filepath.Join(top, manifest)
	// A dangling link is listed too, not reported as missing.
	fi, err := root.Lstat(manifest)
	if err == nil && isLinkEntry(filepath.Join(root.Name(), manifest), fi.Mode()) {
		*links = append(*links, path)
		return nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		if _, cerr := checkRealmJSON(dir); cerr != nil {
			return cerr
		}
		return fmt.Errorf("%s is not a regular file", path)
	}
	data, err := root.ReadFile(manifest)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	rf, err := visit(manifest, path, data)
	if err != nil {
		return err
	}

	for _, name := range rf.SubRealms {
		if !isSubRealmName(name) {
			return fmt.Errorf("%s lists sub-realm %q, which is not the name of a directory next to it", path, name)
		}
		subRel := filepath.Join(rel, name)
		subDir := filepath.Join(top, subRel)
		fi, err := root.Lstat(subRel)
		if err != nil {
			return fmt.Errorf("reading sub-realm %s: %w", subDir, err)
		}
		if isLinkEntry(filepath.Join(root.Name(), subRel), fi.Mode()) {
			*links = append(*links, subDir)
			continue
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s lists sub-realm %q, which is not a directory", path, name)
		}
		if err := walkRealmTree(root, top, subRel, links, visited, visit); err != nil {
			return err
		}
	}
	return nil
}

// rehashRealmTree adds or refreshes the manifest hash (RLMMNFST-013) of the
// realm.json in the directory rel of root, then of each sub-realm it lists,
// recursively, with the guards of walkRealmTree. top is the --dir root was
// opened at. A manifest whose hash already matches is left as it is, byte for
// byte.
func rehashRealmTree(v *schemaValidator, root *os.Root, top, rel string, res *realmRehashResult, visited *[]os.FileInfo) error {
	return walkRealmTree(root, top, rel, &res.Links, visited, func(manifest, path string, data []byte) (*entity.RealmFile, error) {
		// SEC-004: the manifest is checked against its schema before it is changed.
		if err := v.validateRealmManifest(path, data); err != nil {
			return nil, fmt.Errorf("validating before rehashing: %w", err)
		}
		rf, err := entity.ParseRealm(data)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
		computed, err := entity.ComputeRealmHash(data)
		if err != nil {
			return nil, fmt.Errorf("computing the manifest hash of %s: %w", path, err)
		}
		if rf.Hash != "" && rf.Hash == computed {
			res.Unchanged++
			return rf, nil
		}
		if rf.Hash == "" {
			if err := checkCoreAccepts(filepath.Dir(path), path, "hash", manifestMinCore); err != nil {
				return nil, err
			}
		}
		change := realmRehashChange{Realm: rf.Realm.ID, Path: path}
		if rf.Hash != "" {
			old := rf.Hash
			change.OldHash = &old
		}
		out, err := marshalRealmManifest(rf, true)
		if err != nil {
			return nil, err
		}
		if err := v.ctx.Err(); err != nil {
			return nil, fmt.Errorf("interrupted before writing %s: %w", path, err)
		}
		if err := writeBelow(root, manifest, out, "realm.json"); err != nil {
			return nil, err
		}
		change.NewHash = rf.Hash
		res.Updated = append(res.Updated, change)
		return rf, nil
	})
}

func newRealmRehashCmd() *cobra.Command {
	var (
		dir     string
		jsonOut bool
	)

	cmd := &cobra.Command{
		Use:   "rehash",
		Short: "Add or refresh the manifest hash of realm.json",
		Long: `Set the hash of the realm.json in --dir, and of each sub-realm it lists, to the
Blake3 hash of the manifest without its hash field (RLMMNFST-013). A manifest
without a hash gets one; one whose hash is stale gets it rewritten; one whose
hash matches is not touched. Run it after editing realm.json by hand or by a
script: the realm commands keep an existing hash current themselves
(RLMMNFST-014), and realm init writes none.

Adding a hash needs a dev.steerspec.core pin of ` + manifestMinCore.String() + ` or later, whose realm
schema accepts it. A realm.json or a sub-realm directory that is a symbolic
link is listed and never followed, so nothing outside --dir is written.
Versions are never bumped.

Examples:
  strspc realm rehash
  strspc realm rehash --dir ./specs --json`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := os.OpenRoot(dir)
			if err != nil {
				if _, cerr := checkRealmJSON(dir); cerr != nil {
					return cerr
				}
				return fmt.Errorf("opening %s: %w", dir, err)
			}
			defer func() { _ = root.Close() }()
			res := realmRehashResult{}
			if err := rehashRealmTree(newSchemaValidator(cmd.Context()), root, dir, ".", &res, &[]os.FileInfo{}); err != nil {
				return err
			}

			w := cmd.OutOrStdout()
			if jsonOut {
				if res.Updated == nil {
					res.Updated = []realmRehashChange{}
				}
				if res.Links == nil {
					res.Links = []string{}
				}
				return writeJSONOutput(w, res)
			}

			for _, c := range res.Updated {
				old := "none"
				if c.OldHash != nil {
					old = *c.OldHash
				}
				writeln(w, brandStyle.Render("Rehashed realm "+printableRealmID(c.Realm))+descStyle.Render(fmt.Sprintf(" (%s)", coverageCell(c.Path))))
				writeln(w, descStyle.Render(fmt.Sprintf("  %s → %s", coverageCell(old), c.NewHash)))
			}
			for _, p := range res.Links {
				writeln(w, descStyle.Render(fmt.Sprintf("Skipped %s (a symbolic link, not followed: rehash its target where it lives)", coverageCell(p))))
			}
			writeln(w, descStyle.Render(fmt.Sprintf("%d manifest(s) updated, %d unchanged, %d skipped", len(res.Updated), res.Unchanged, len(res.Links))))
			return nil
		},
	}

	cmd.Flags().StringVar(&dir, "dir", "./rules", "realm directory")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")
	return cmd
}
