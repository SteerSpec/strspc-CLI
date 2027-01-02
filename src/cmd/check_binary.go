package cmd

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/result"
)

// binaryFileNotices returns one CHK004 warning per section of diff that
// shows a binary file, whose contents the evaluator therefore never reads:
// the "Binary files differ" a generated diff writes for one
// (binarySectionsAsBinary), the "Binary files a/X and b/Y differ" of a
// --diff-file made by git without --text, or a "GIT binary patch". The
// warning names the file by its post-image path; the renderers escape it as
// they do every path. It changes no exit code.
func binaryFileNotices(diff string) []result.Diagnostic {
	var out []result.Diagnostic
	for _, sec := range splitDiffSections(diff) {
		if !isBinarySection(sec) {
			continue
		}
		p, ok := diffHeaderPath(sec)
		if !ok {
			p = movedTo(sec)
		}
		out = append(out, result.Diagnostic{
			Module:   "strspc",
			Code:     "CHK004",
			Severity: result.Warning,
			Path:     p,
			Message:  "binary file: its contents were not evaluated",
		})
	}
	return out
}

// isBinarySection reports whether a section of a diff shows a binary file:
// one of its header lines, before any hunk, is git's "Binary files … differ"
// or "GIT binary patch".
func isBinarySection(section string) bool {
	if !strings.HasPrefix(section, "diff --git ") {
		return false
	}
	_, rest, _ := strings.Cut(section, "\n")
	for _, line := range strings.Split(rest, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			return false
		case line == "GIT binary patch",
			strings.HasPrefix(line, "Binary files ") && strings.HasSuffix(line, " differ"):
			return true
		}
	}
	return false
}

// movedTo returns the path a `rename to` or `copy to` header line of
// section names, for a section whose `diff --git` header names two paths;
// "" when it has none or can't be read.
func movedTo(section string) string {
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "@@") {
			break
		}
		for _, prefix := range []string{"rename to ", "copy to "} {
			v, ok := strings.CutPrefix(line, prefix)
			if !ok {
				continue
			}
			if strings.HasPrefix(v, "\"") {
				unq, err := strconv.Unquote(v)
				if err != nil {
					return ""
				}
				v = unq
			}
			return path.Clean(filepath.ToSlash(v))
		}
	}
	return ""
}
