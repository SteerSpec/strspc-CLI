package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/rulerefs"
)

// refsConfigPath is where RF008 findings point: the coverage set they belong
// to is configured there.
const refsConfigPath = ".strspc/config.yaml"

// refsCoverageSet is a validated entry of refs.coverage.
type refsCoverageSet struct {
	field    string // refs.coverage[i], for errors
	entities []string
	files    []string // globs, relative to the project root
	states   []string // empty means rulerefs' default: D, P and I
}

// buildRefsCoverage validates refs.coverage. The config.v1 schema refuses
// most of what it checks already; an entry that passes a looser schema but
// can't be run is still a configuration error here.
func buildRefsCoverage(entries []refsCoverageConfig) ([]refsCoverageSet, error) {
	sets := make([]refsCoverageSet, 0, len(entries))
	for i, e := range entries {
		set := refsCoverageSet{field: fmt.Sprintf("refs.coverage[%d]", i)}
		for _, id := range e.Entities {
			if id = strings.TrimSpace(id); id != "" {
				set.entities = append(set.entities, id)
			}
		}
		if len(set.entities) == 0 {
			return nil, fmt.Errorf("%s in .strspc/config.yaml: entities must name at least one entity", set.field)
		}
		for _, g := range e.Files {
			g = strings.TrimSpace(g)
			if g == "" {
				continue
			}
			if _, err := path.Match(g, ""); err != nil {
				return nil, fmt.Errorf("%s in .strspc/config.yaml: invalid files glob %q: %w", set.field, g, err)
			}
			set.files = append(set.files, g)
		}
		if len(set.files) == 0 {
			return nil, fmt.Errorf("%s in .strspc/config.yaml: files must list at least one glob", set.field)
		}
		// states: [] decodes to an empty list, an absent key to nil: only the
		// absent key means the default (SPCFGCOV-004, SPCFGCOV-006).
		if e.States != nil && len(e.States) == 0 {
			return nil, fmt.Errorf("%s in .strspc/config.yaml: states must list at least one state, or be left out for D, P and I (SPCFGCOV-004)", set.field)
		}
		set.states = normalizeStateCodes(e.States)
		if err := validateStateCodes(set.field+".states", set.states); err != nil {
			return nil, err
		}
		sets = append(sets, set)
	}
	return sets, nil
}

// runRefsCoverage checks each coverage set against checker: every rule of the
// set's entities, in its states, must be cited by one of the files its globs
// match in the whole project, whatever paths and patterns the main scan uses.
// The citations in those files are judged too, but a file in checked, the
// slash paths already judged, is not reported again; runRefsCoverage adds the
// files it judges to checked. A glob that matches no file is a configuration
// error, since the set would no longer read what it names.
//
// An Entity file or a realm.json in ruleFiles doesn't count (SPCFGCOV-007):
// it names each rule it defines. It isn't read for the set, so its findings
// stay with the main scan. A glob that matches only such files isn't an
// error: every rule is then uncited, and RF008 says why.
func runRefsCoverage(cwd string, checker *rulerefs.Checker, sets []refsCoverageSet, checked, ruleFiles map[string]bool) ([]result.Diagnostic, error) {
	if len(sets) == 0 {
		return nil, nil
	}
	listed, err := refsListFiles(cwd, []string{"."})
	if err != nil {
		return nil, err
	}
	listed = slices.DeleteFunc(listed, func(f string) bool {
		info, err := os.Lstat(filepath.Join(cwd, filepath.FromSlash(f)))
		return err != nil || !info.Mode().IsRegular() // deleted, a link or a submodule
	})

	var diags []result.Diagnostic
	for _, set := range sets {
		var files, onlyRuleFiles []string
		for _, g := range set.files {
			n, skipped := len(files), 0
			for _, f := range listed {
				if !refsGlobMatch([]string{g}, f) {
					continue
				}
				if ruleFiles[f] {
					skipped++
					continue
				}
				files = append(files, f)
			}
			switch {
			case len(files) > n:
			case skipped > 0:
				onlyRuleFiles = append(onlyRuleFiles, printableText(g))
			default:
				return nil, fmt.Errorf("%s in .strspc/config.yaml: no file matches %q", set.field, printableText(g))
			}
		}
		slices.Sort(files)
		files = slices.Compact(files)

		checker.ResetCoverage()
		for _, f := range files {
			data, ok, err := readRefsFile(cwd, f)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			found := checker.CheckText(printableText(f), data)
			if !checked[f] {
				checked[f] = true
				diags = append(diags, found.Diagnostics...)
			}
		}
		res, err := checker.Coverage(set.entities, set.states)
		if err != nil {
			return nil, fmt.Errorf("%s in .strspc/config.yaml: %w", set.field, err)
		}
		globs := make([]string, len(set.files))
		for i, g := range set.files {
			globs[i] = printableText(g)
		}
		hint := ""
		if len(onlyRuleFiles) > 0 {
			hint = fmt.Sprintf(" (%s matches only Entity files and realm.json, which don't count: SPCFGCOV-007)", strings.Join(onlyRuleFiles, ", "))
		}
		for _, d := range res.Diagnostics {
			d.Path = refsConfigPath
			d.Message += ": " + strings.Join(globs, ", ") + hint
			diags = append(diags, d)
		}
	}
	return diags, nil
}

// readRefsFile reads f, a slash path relative to cwd. ok is false for a binary
// file, which holds no citation.
func readRefsFile(cwd, f string) (data []byte, ok bool, err error) {
	data, err = os.ReadFile(filepath.Join(cwd, filepath.FromSlash(f)))
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", printableText(f), err)
	}
	if bytes.IndexByte(data[:min(len(data), refsBinaryProbe)], 0) >= 0 {
		return nil, false, nil
	}
	return data, true, nil
}
