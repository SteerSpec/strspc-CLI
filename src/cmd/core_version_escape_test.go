package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
)

// escRef is a pin holding a terminal escape, as a pull request could write
// in the config or a realm.json.
const escRef = "v1.20.0\x1b[31m"

func assertPinEscaped(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "\x1b") {
		t.Errorf("raw ESC printed:\n%q", out)
	}
	testutil.AssertContains(t, out, `v1.20.0\x1b[31m`)
}

func TestCoreVersionEscapesTheRealmPin(t *testing.T) {
	dir := setupCoreVersionProject(t, olderCore)
	writeRefsFile(t, dir, "rules/realm.json", strings.Replace(readBytes(t, "rules/realm.json"),
		"@"+olderCore+"/rules/core", "@"+olderCore+`\u001b[31m/rules/core`, 1))
	out, _ := testutil.ExecuteCommand(NewRootCmd(), "lint", "rules", "--core-version", newerCore)
	assertPinEscaped(t, out)
}

func TestCoreVersionEscapesTheConfigPin(t *testing.T) {
	var errOut bytes.Buffer
	r := &checkRun{ctx: t.Context(), errOut: &errOut, opts: checkOptions{verbose: true, coreVersion: newerCore}}
	r.entries = []ruleresolve.SourceEntry{{Source: "github://SteerSpec/strspc-rules@" + escRef + "/rules/core"}}
	if _, ok := coreRuleSourceRef(r.entries[0].Source); !ok {
		t.Skip("the GitHub reference parser refuses the ref before it can be printed")
	}
	tag, pinned, err := applyCoreVersion(r.ctx, r.entries, newerCore)
	if err != nil {
		t.Fatal(err)
	}
	r.coreTag, r.corePinned = tag, pinned
	r.logCoreVersion()
	assertPinEscaped(t, errOut.String())

	out := r.output(exitOK, nil)
	assertPinEscaped(t, r.summaryLine(&out))
	assertPinEscaped(t, coreVersionLine(tag, "the config pins", pinned))
	// JSON keeps the raw value; its own escaping makes it safe.
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertContains(t, string(data), `"core_pinned":"v1.20.0\u001b[31m"`)
}
