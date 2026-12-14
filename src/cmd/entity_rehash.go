package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/entityops"
)

// rehashChange records one entity file whose rule_set.hash was rewritten.
type rehashChange struct {
	Entity  string  `json:"entity"`
	Path    string  `json:"path"`
	OldHash *string `json:"old_hash"`
	NewHash string  `json:"new_hash"`
}

// rehashResult is the JSON output of `strspc entity rehash`.
type rehashResult struct {
	Updated   []rehashChange `json:"updated"`
	Unchanged int            `json:"unchanged"`
	// Skipped lists .json files under --dir that are not entity files (no valid
	// entity.id). They are never rewritten.
	Skipped []string `json:"skipped"`
	// Links lists .json files under --dir that are symbolic links. They are
	// never written: the target may lie outside --dir, and a target inside it
	// is rehashed on its own.
	Links []string `json:"links"`
}

// staleHash is one rule_set.hash that rehash would rewrite: null, or not the
// hash computed for its Entity.
type staleHash struct {
	Path string `json:"path"`
	// Entity is the Entity's EUID, or for a contained Entity the EUIDs from
	// the file's Entity down to it, joined by " > ", such as RST > RSTVRS, as
	// strspc-manager names a contained Entity.
	Entity   string  `json:"entity"`
	Stored   *string `json:"stored"`
	Computed string  `json:"computed"`
}

// rehashCheckResult is the JSON output of `strspc entity rehash --check`.
type rehashCheckResult struct {
	Stale   []staleHash `json:"stale"`
	Current int         `json:"current"`
	Skipped []string    `json:"skipped"`
	Links   []string    `json:"links"`
}

// notEntityError reports a JSON file that parsed but carries no valid entity.id.
// entity.Parse only unmarshals, so an unrelated file such as metadata.json would
// otherwise be rewritten as an empty entity.
type notEntityError struct {
	path string
	err  error
}

func (e *notEntityError) Error() string {
	return fmt.Sprintf("%s is not an entity file: %v", e.path, e.err)
}

func (e *notEntityError) Unwrap() error { return e.err }

// rehashEntity compares the stored rule_set.hash with the blake3 hash of the
// file's raw bytes (what lint RL011 verifies), and each sub-entity's hash with
// the hash of its own JSON (what entityops stamps on sub-entity operations),
// and returns the hashes that are null or differ. When write is set and any
// do, it refreshes timestamp and hash via entityops.UpdateMeta and rewrites
// the file. Fresh files, and every file when write is unset, are left
// untouched.
func rehashEntity(v *schemaValidator, dir, path string, data []byte, ef *entity.File, write bool) (*rehashChange, []staleHash, error) {
	if err := entityops.ValidateEUID(ef.Entity.ID); err != nil {
		return nil, nil, &notEntityError{path: path, err: err}
	}
	// SEC-004: the file is checked against its schema before it is read
	// further or changed.
	if err := v.validateEntityFile(path, data); err != nil {
		return nil, nil, fmt.Errorf("validating before rehashing: %w", err)
	}
	computed, err := entity.ComputeHash(data)
	if err != nil {
		return nil, nil, fmt.Errorf("computing hash for %s: %w", path, err)
	}
	var stale []staleHash
	if ef.RuleSet.Hash == nil || *ef.RuleSet.Hash != computed {
		stale = append(stale, staleHash{Path: path, Entity: ef.Entity.ID, Stored: ef.RuleSet.Hash, Computed: computed})
	}
	if _, err := rehashSubEntities(ef, path, ef.Entity.ID, write, &stale); err != nil {
		return nil, nil, fmt.Errorf("rehashing sub-entities of %s: %w", path, err)
	}
	if len(stale) == 0 || !write {
		return nil, stale, nil
	}

	change := &rehashChange{Entity: ef.Entity.ID, Path: path, OldHash: ef.RuleSet.Hash}
	if err := entityops.UpdateMeta(ef); err != nil {
		return nil, nil, fmt.Errorf("updating metadata for %s: %w", path, err)
	}
	if err := v.ctx.Err(); err != nil {
		return nil, nil, fmt.Errorf("interrupted before writing %s: %w", path, err)
	}
	if err := replaceEntityFileBelow(dir, path, ef); err != nil {
		return nil, nil, err
	}
	change.NewHash = *ef.RuleSet.Hash
	return change, stale, nil
}

// rehashSubEntities appends to stale every sub-entity of ef (recursively)
// whose stored hash is null or stale, each named by its EUID path below
// entityPath, the path of ef. With write set, it refreshes the hash of each
// such sub-entity, and of each one holding such a sub-entity at any depth. It
// reports whether any sub-entity, at any depth, is stale.
//
// Each sub-entity's hash is computed before its own sub-entities are
// rewritten, so the comparison is with the file as it was read.
func rehashSubEntities(ef *entity.File, path, entityPath string, write bool, stale *[]staleHash) (bool, error) {
	changed := false
	for i := range ef.SubEntities {
		sub := &ef.SubEntities[i]
		subPath := entityPath + " > " + sub.Entity.ID
		data, err := json.Marshal(sub)
		if err != nil {
			return false, fmt.Errorf("marshaling %s: %w", sub.Entity.ID, err)
		}
		computed, err := entity.ComputeHash(data)
		if err != nil {
			return false, fmt.Errorf("computing hash for %s: %w", sub.Entity.ID, err)
		}
		isStale := sub.RuleSet.Hash == nil || *sub.RuleSet.Hash != computed
		if isStale {
			*stale = append(*stale, staleHash{Path: path, Entity: subPath, Stored: sub.RuleSet.Hash, Computed: computed})
		}
		nestedChanged, err := rehashSubEntities(sub, path, subPath, write, stale)
		if err != nil {
			return false, err
		}
		if !nestedChanged && !isStale {
			continue
		}
		changed = true
		if !write {
			continue
		}
		if err := entityops.UpdateMeta(sub); err != nil {
			return false, fmt.Errorf("updating metadata for %s: %w", sub.Entity.ID, err)
		}
	}
	return changed, nil
}

func newEntityRehashCmd() *cobra.Command {
	var (
		all     bool
		check   bool
		dir     string
		jsonOut bool
	)

	cmd := &cobra.Command{
		Use:   "rehash [EUID]",
		Short: "Recompute stale or missing rule_set hashes",
		Long: `Recompute rule_set.hash (and timestamp) for entity files whose stored hash is
null or does not match the file contents. Sub-entities are repaired the same way,
each over its own JSON, and a file is rewritten when it or any sub-entity was
stale. Files whose hashes are all consistent are not touched. Versions are never
bumped. A .json file without a valid entity.id is never rewritten: --all reports
it as skipped and the single-file form fails. Symbolic links are not followed,
since the file they point to may lie outside --dir: --all lists them as skipped
and the single-file form fails. Useful after bulk imports or hand edits.

--check writes nothing. It lists each hash rehash would rewrite, a null one
included, with the file, the Entity ("RST > RSTVRS" for an Entity contained in
RST, at any depth), and the stored and computed hash, and exits 1 when there is
any, 0 when all are current. A contained Entity's hash is computed over its own
JSON, as rehash writes it, with every hash in it taken as null. lint reports a
wrong hash on any Entity, contained ones included, as RL011, but skips a null
one; --check fails on it too, since rehash would fill it. realm.json is not an
entity file: realm rehash keeps its hash.

Examples:
  strspc entity rehash MYE
  strspc entity rehash --all --dir ./specs --json
  strspc entity rehash --all --check`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) == 1) {
				return fmt.Errorf("specify exactly one of <EUID> or --all")
			}

			var res rehashResult
			var stale []staleHash
			// One validator, so each schema is compiled once for the walk.
			validator := newSchemaValidator(cmd.Context())

			if all {
				err := entity.WalkEntityFiles(dir, func(path string, data []byte, ef *entity.File, parseErr error) error {
					// The walk has already read through a link; writing back
					// through it could change a file outside --dir.
					if link, err := isLinkPath(path); err != nil {
						return fmt.Errorf("reading %s: %w", path, err)
					} else if link {
						res.Links = append(res.Links, path)
						return nil
					}
					if parseErr != nil {
						return fmt.Errorf("reading %s: %w", path, parseErr)
					}
					change, fileStale, err := rehashEntity(validator, dir, path, data, ef, !check)
					var notEntity *notEntityError
					if errors.As(err, &notEntity) {
						res.Skipped = append(res.Skipped, path)
						return nil
					}
					if err != nil {
						return err
					}
					stale = append(stale, fileStale...)
					if change == nil && len(fileStale) == 0 {
						res.Unchanged++
					} else if change != nil {
						res.Updated = append(res.Updated, *change)
					}
					return nil
				})
				if err != nil {
					return err
				}
			} else {
				if err := entityops.ValidateEUID(args[0]); err != nil {
					return err
				}
				path := resolveEntityPath(dir, args[0])
				// Fail closed: a path whose link status can't be read is not
				// read either.
				if link, err := isLinkPath(path); err != nil {
					return fmt.Errorf("reading entity file: %w", err)
				} else if link {
					return fmt.Errorf("%s is a symbolic link; rehash its target where it lives", path)
				}
				// replaceEntityFile below never writes through a link, even
				// one swapped in after this check.
				data, err := os.ReadFile(path)
				if err != nil {
					return fmt.Errorf("reading entity file: %w", err)
				}
				ef, err := entity.Parse(data)
				if err != nil {
					return fmt.Errorf("parsing %s: %w", path, err)
				}
				change, fileStale, err := rehashEntity(validator, dir, path, data, ef, !check)
				if err != nil {
					return err
				}
				stale = append(stale, fileStale...)
				if change == nil && len(fileStale) == 0 {
					res.Unchanged++
				} else if change != nil {
					res.Updated = append(res.Updated, *change)
				}
			}

			w := cmd.OutOrStdout()
			if check {
				return reportRehashCheck(w, jsonOut, &res, stale)
			}

			if jsonOut {
				if res.Updated == nil {
					res.Updated = []rehashChange{}
				}
				if res.Skipped == nil {
					res.Skipped = []string{}
				}
				if res.Links == nil {
					res.Links = []string{}
				}
				return writeJSONOutput(w, res)
			}

			for _, c := range res.Updated {
				old := "null"
				if c.OldHash != nil {
					old = *c.OldHash
				}
				writeln(w, brandStyle.Render(fmt.Sprintf("Rehashed %s", c.Entity))+descStyle.Render(fmt.Sprintf(" (%s)", c.Path)))
				writeln(w, descStyle.Render(fmt.Sprintf("  %s → %s", old, c.NewHash)))
			}
			for _, p := range res.Skipped {
				writeln(w, descStyle.Render(fmt.Sprintf("Skipped %s (not an entity file)", p)))
			}
			for _, p := range res.Links {
				writeln(w, descStyle.Render(fmt.Sprintf("Skipped %s (a symbolic link, not followed: rehash its target where it lives)", p)))
			}
			writeln(w, descStyle.Render(fmt.Sprintf("%d entity file(s) updated, %d unchanged, %d skipped", len(res.Updated), res.Unchanged, len(res.Skipped)+len(res.Links))))

			return nil
		},
	}

	cmd.Flags().BoolVar(&all, "all", false, "rehash every entity file under --dir (recursive)")
	cmd.Flags().BoolVar(&check, "check", false, "write nothing; list the hashes rehash would rewrite and exit 1 when there is any")
	cmd.Flags().StringVar(&dir, "dir", "./rules", "realm directory")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")

	return cmd
}

// reportRehashCheck writes the result of rehash --check, and returns an error,
// so the command exits 1, when any hash is stale.
func reportRehashCheck(w io.Writer, jsonOut bool, res *rehashResult, stale []staleHash) error {
	files := map[string]bool{}
	for _, s := range stale {
		files[s.Path] = true
	}
	if jsonOut {
		out := rehashCheckResult{Stale: stale, Current: res.Unchanged, Skipped: res.Skipped, Links: res.Links}
		if out.Stale == nil {
			out.Stale = []staleHash{}
		}
		if out.Skipped == nil {
			out.Skipped = []string{}
		}
		if out.Links == nil {
			out.Links = []string{}
		}
		if err := writeJSONOutput(w, out); err != nil {
			return err
		}
	} else {
		for _, s := range stale {
			stored := "null"
			if s.Stored != nil {
				stored = printableText(*s.Stored)
			}
			writeln(w, fmt.Sprintf("%s: %s stored %s, computed %s",
				printableText(s.Path), printableText(s.Entity), stored, s.Computed))
		}
		for _, p := range res.Skipped {
			writeln(w, descStyle.Render(fmt.Sprintf("Skipped %s (not an entity file)", printableText(p))))
		}
		for _, p := range res.Links {
			writeln(w, descStyle.Render(fmt.Sprintf("Skipped %s (a symbolic link, not followed: check its target where it lives)", printableText(p))))
		}
		writeln(w, descStyle.Render(fmt.Sprintf("%d stale hash(es) in %d entity file(s), %d file(s) current, %d skipped",
			len(stale), len(files), res.Unchanged, len(res.Skipped)+len(res.Links))))
	}
	if len(stale) > 0 {
		return fmt.Errorf("%d rule_set hash(es) out of date in %d entity file(s); run strspc entity rehash to rewrite them", len(stale), len(files))
	}
	return nil
}
