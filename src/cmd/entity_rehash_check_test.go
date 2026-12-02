package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/entityops"
)

const zeroHash = "blake3:0000000000000000000000000000000000000000000000000000000000000000"

// nestedEntity returns the Entity RST, which contains RSTVRS, which contains
// RSTVRSX, with every hash current.
func nestedEntity(t *testing.T) *entity.File {
	t.Helper()
	leaf := func(id, parent string) entity.File {
		return entity.File{
			Schema:  "./_schema/entity.v1.schema.json",
			Entity:  entity.Entity{ID: id, Title: id, Parent: parent},
			RuleSet: entity.RuleSet{Version: "0.1.0", Timestamp: "2026-01-01T00:00:00Z"},
			Rules:   []entity.Rule{makeRule(id+"-001", "D", "Rule of "+id, "github:alice")},
			Notes:   []entity.Note{},
		}
	}
	f := leaf("RST", "")
	sub := leaf("RSTVRS", "RST")
	sub.SubEntities = []entity.File{leaf("RSTVRSX", "RSTVRS")}
	f.SubEntities = []entity.File{sub}
	for _, e := range []*entity.File{&f.SubEntities[0].SubEntities[0], &f.SubEntities[0], &f} {
		// Hashed by hand, not by UpdateMeta: the timestamp stays in the
		// past, so a rewrite that refreshes it shows in the bytes.
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		h, err := entity.ComputeHash(data)
		if err != nil {
			t.Fatal(err)
		}
		e.RuleSet.Hash = &h
	}
	return &f
}

// writeNested writes f as RST.json in dir, after corrupt has changed it, and
// returns the file's bytes.
func writeNested(t *testing.T, dir string, corrupt func(f *entity.File)) []byte {
	t.Helper()
	f := nestedEntity(t)
	if corrupt != nil {
		corrupt(f)
	}
	path := filepath.Join(dir, "RST.json")
	if err := replaceEntityFile(path, f); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func setHash(e *entity.File, h string) { e.RuleSet.Hash = &h }

func TestEntityRehashCheck(t *testing.T) {
	cases := []struct {
		name    string
		corrupt func(f *entity.File)
		want    []string // stale Entities
	}{
		{"all current", nil, nil},
		{"file's Entity", func(f *entity.File) { setHash(f, zeroHash) }, []string{"RST"}},
		{"contained Entity", func(f *entity.File) { setHash(&f.SubEntities[0], zeroHash) }, []string{"RST > RSTVRS"}},
		{"two levels deep", func(f *entity.File) { setHash(&f.SubEntities[0].SubEntities[0], zeroHash) }, []string{"RST > RSTVRS > RSTVRSX"}},
		{"null contained hash", func(f *entity.File) { f.SubEntities[0].RuleSet.Hash = nil }, []string{"RST > RSTVRS"}},
	}
	for _, tc := range cases {
		for _, args := range [][]string{{"RST"}, {"--all"}} {
			t.Run(tc.name+" "+args[0], func(t *testing.T) {
				dir := t.TempDir()
				before := writeNested(t, dir, tc.corrupt)
				path := filepath.Join(dir, "RST.json")
				old := time.Now().Add(-time.Hour).Truncate(time.Second)
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}

				full := append([]string{"entity", "rehash", "--check", "--dir", dir}, args...)
				out, err := testutil.ExecuteCommand(NewRootCmd(), full...)
				if tc.want == nil {
					if err != nil {
						t.Fatalf("unexpected error: %v\n%s", err, out)
					}
					testutil.AssertContains(t, out, "0 stale hash(es) in 0 entity file(s), 1 file(s) current")
				} else {
					if err == nil {
						t.Fatalf("--check passed with a stale hash:\n%s", out)
					}
					if code := exitCodeOf(err); code != exitViolations {
						t.Errorf("exit code = %d, want %d", code, exitViolations)
					}
					lines := 0
					for _, l := range strings.Split(out, "\n") {
						if strings.HasPrefix(l, path+": ") {
							lines++
						}
					}
					if lines != len(tc.want) {
						t.Errorf("%d stale line(s), want %d:\n%s", lines, len(tc.want), out)
					}
					for _, e := range tc.want {
						testutil.AssertContains(t, out, path+": "+e+" stored ")
					}
				}

				after, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(before, after) {
					t.Error("--check changed the file")
				}
				if fi, err := os.Stat(path); err != nil || !fi.ModTime().Equal(old) {
					t.Errorf("--check touched the file: %v %v", fi.ModTime(), err)
				}
			})
		}
	}
}

// The stale line names the stored and the computed hash, and the computed one
// is what plain rehash then writes.
func TestEntityRehashCheckNamesBothHashes(t *testing.T) {
	dir := t.TempDir()
	writeNested(t, dir, func(f *entity.File) { setHash(&f.SubEntities[0], zeroHash) })
	want := *nestedEntity(t).SubEntities[0].RuleSet.Hash

	out, err := testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", "--check", "RST", "--dir", dir)
	if err == nil {
		t.Fatal("want an error")
	}
	testutil.AssertContains(t, out, "RST > RSTVRS stored "+zeroHash+", computed "+want)
	testutil.AssertContains(t, err.Error(), "1 rule_set hash(es) out of date in 1 entity file(s)")
}

func TestEntityRehashCheckJSON(t *testing.T) {
	dir := t.TempDir()
	writeNested(t, dir, func(f *entity.File) {
		setHash(f, zeroHash)
		f.SubEntities[0].SubEntities[0].RuleSet.Hash = nil
	})
	writeFreshEntity(t, dir, "TST")
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(`{"name":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", "--check", "--all", "--json", "--dir", dir)
	if err == nil {
		t.Fatal("want an error")
	}
	var got rehashCheckResult
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got.Stale) != 2 || got.Stale[0].Entity != "RST" || got.Stale[1].Entity != "RST > RSTVRS > RSTVRSX" {
		t.Fatalf("stale = %+v", got.Stale)
	}
	if got.Stale[0].Stored == nil || *got.Stale[0].Stored != zeroHash || got.Stale[1].Stored != nil {
		t.Errorf("stored hashes = %+v", got.Stale)
	}
	if got.Current != 1 || len(got.Skipped) != 1 || got.Links == nil {
		t.Errorf("current %d, skipped %v, links %v", got.Current, got.Skipped, got.Links)
	}

	// All current: empty lists, not null, and exit 0.
	dir = t.TempDir()
	writeNested(t, dir, nil)
	out, err = testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", "--check", "--all", "--json", "--dir", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, `"stale": []`)
	testutil.AssertContains(t, out, `"skipped": []`)
	testutil.AssertContains(t, out, `"links": []`)
}

// Human output lists skipped files and links as rehash does, through
// printableText.
func TestEntityRehashCheckHumanSkipped(t *testing.T) {
	dir := t.TempDir()
	writeNested(t, dir, nil)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(`{"name":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "RST.json"), filepath.Join(dir, "LNK.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	out, err := testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", "--check", "--all", "--dir", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "meta.json (not an entity file)")
	testutil.AssertContains(t, out, "LNK.json (a symbolic link")
	testutil.AssertContains(t, out, "1 file(s) current, 2 skipped")
}

// legacyRehashSubEntities is rehashSubEntities as it was before --check:
// plain rehash must still write exactly what it wrote.
func legacyRehashSubEntities(ef *entity.File) (bool, error) {
	changed := false
	for i := range ef.SubEntities {
		sub := &ef.SubEntities[i]
		nestedChanged, err := legacyRehashSubEntities(sub)
		if err != nil {
			return false, err
		}
		data, err := json.Marshal(sub)
		if err != nil {
			return false, err
		}
		computed, err := entity.ComputeHash(data)
		if err != nil {
			return false, err
		}
		if !nestedChanged && sub.RuleSet.Hash != nil && *sub.RuleSet.Hash == computed {
			continue
		}
		if err := entityops.UpdateMeta(sub); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// legacyRehash writes what plain rehash wrote before --check for the file at
// path, or leaves it when every hash was current.
func legacyRehash(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := entity.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	subsChanged, err := legacyRehashSubEntities(ef)
	if err != nil {
		t.Fatal(err)
	}
	computed, err := entity.ComputeHash(data)
	if err != nil {
		t.Fatal(err)
	}
	if !subsChanged && ef.RuleSet.Hash != nil && *ef.RuleSet.Hash == computed {
		return
	}
	if err := entityops.UpdateMeta(ef); err != nil {
		t.Fatal(err)
	}
	if err := replaceEntityFile(path, ef); err != nil {
		t.Fatal(err)
	}
}

// Plain rehash writes byte for byte what it wrote before the compute and write
// steps were split for --check. The timestamp is to the second, so a run that
// straddles a second is retried.
func TestEntityRehashOutputUnchanged(t *testing.T) {
	corruptions := map[string]func(f *entity.File){
		"file's Entity": func(f *entity.File) { setHash(f, zeroHash) },
		"contained":     func(f *entity.File) { setHash(&f.SubEntities[0], zeroHash) },
		"two deep":      func(f *entity.File) { setHash(&f.SubEntities[0].SubEntities[0], zeroHash) },
		"null deep and stale top": func(f *entity.File) {
			f.SubEntities[0].SubEntities[0].RuleSet.Hash = nil
			setHash(f, zeroHash)
		},
		"current": nil,
	}
	for name, corrupt := range corruptions {
		t.Run(name, func(t *testing.T) {
			for attempt := 0; ; attempt++ {
				newDir, oldDir := t.TempDir(), t.TempDir()
				writeNested(t, newDir, corrupt)
				writeNested(t, oldDir, corrupt)
				start := time.Now().Unix()
				if out, err := testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", "RST", "--dir", newDir); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				legacyRehash(t, filepath.Join(oldDir, "RST.json"))
				got, _ := os.ReadFile(filepath.Join(newDir, "RST.json"))
				want, _ := os.ReadFile(filepath.Join(oldDir, "RST.json"))
				if bytes.Equal(got, want) {
					assertFileHashFresh(t, newDir, "RST")
					return
				}
				if time.Now().Unix() == start || attempt == 2 {
					t.Fatalf("rehash output differs from before:\n%s\nwant:\n%s", got, want)
				}
				t.Logf("retrying %s: the run straddled a second", name)
			}
		})
	}
}
