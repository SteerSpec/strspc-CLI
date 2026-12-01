package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// strspc init suggests scope global for the project's own rules, and says
// what local would limit them to (SPCFGSRC-004, SPCFGSRC-005).
func TestInitSuggestsGlobalScopeForLocalRules(t *testing.T) {
	dir := t.TempDir()
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "init", dir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cfg := readFile(t, filepath.Join(dir, ".strspc", "config.yaml"))
	testutil.AssertContains(t, cfg, "  # - source: ./rules/\n  #   scope: global\n")
	testutil.AssertContains(t, cfg, "local would limit them to files under ./rules/")
	if strings.Contains(cfg, "scope: local") {
		t.Errorf("init suggests scope: local:\n%s", cfg)
	}
}

// realm init's tip suggests scope global too, for the default rules
// directory and a config whose rules: key lists no local source.
func TestRealmInitTipSuggestsGlobalScope(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".strspc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "config.yaml"), []byte("rules:\n  - source: github://SteerSpec/strspc-rules@v1.0.0/rules\n    scope: global\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", "rules")
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "    scope: global")
	testutil.AssertContains(t, out, "local would limit them to files under rules")
	testutil.AssertNotContains(t, out, "scope: local")
}

// doctor warns about a source with scope local that isn't a directory of the
// project (SPCFGSRC-006): a github:// source, a path leaving the project, or
// one that doesn't exist. A local directory of the project passes.
func TestDoctorScopeLocalOutsideProject(t *testing.T) {
	fakeDoctorHost(t)
	for name, source := range map[string]string{
		"github":  "github://o/r@v1.0.0/rules",
		"outside": "../elsewhere/",
		"missing": "./nope/",
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeDoctorProject(t, "rules:\n  - source: "+source+"\n    scope: local\n")
			report, _ := runDoctorJSON(t, dir) // a missing source fails sources.state, not this check
			c := assertDoctorStatus(t, report, "config.scopes", "", doctorWarn)
			testutil.AssertContains(t, c.Message, "SPCFGSRC-006")
			testutil.AssertContains(t, c.Remedy, "scope: global")
		})
	}
	dir := writeDoctorProject(t, "rules:\n  - source: ./rules/\n    scope: local\n  - source: github://o/r@v1.0.0/rules\n    scope: global\n")
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	report, _ := runDoctorJSON(t, dir)
	assertDoctorStatus(t, report, "config.scopes", "", doctorPass)
}

func TestIsProjectDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeRefsFile(t, dir, "file.json", "{}")
	for source, want := range map[string]bool{
		"./rules/": true, "rules": true, ".": true,
		"file.json": false, "": false, "  ": false, "../x": false, filepath.Join(dir, "rules"): false, "github://o/r@v1/rules": false,
	} {
		if got := isProjectDir(dir, source); got != want {
			t.Errorf("isProjectDir(%q) = %v, want %v", source, got, want)
		}
	}
	if isProjectDir(filepath.Join(dir, "missing"), ".") {
		t.Error("a missing project holds no directory")
	}
}

// A config that lists the realm as a local source gets no tip.
func TestRealmInitNoTipWhenReferenced(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".strspc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "config.yaml"), []byte("rules:\n  - source: ./rules/\n    scope: global\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", "rules")
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	testutil.AssertNotContains(t, out, "Tip: Add this under")
}

func TestConfigReferences(t *testing.T) {
	root := t.TempDir()
	realm := filepath.Join(root, "rules")
	for cfg, want := range map[string]bool{
		"rules:\n  - source: ./rules/\n":                        true,
		"rules:\n  - source: rules\n":                           true,
		"rules:\n  - source: rules/\n":                          true,
		"rules:\n  - source: " + filepath.ToSlash(realm) + "\n": true,
		"rules: []\n": false,
		"rules:\n  - source: github://o/r@v1/rules\n":                false,
		"rules:\n  - source: ./rules/sub/\n":                         false,
		"rules:\n  - source: \"\"\n":                                 false,
		"rules: [\n":                                                 false,
		"# rules mentioned only in a comment: ./rules/\nrules: []\n": false,
	} {
		if got := configReferences([]byte(cfg), root, realm); got != want {
			t.Errorf("configReferences(%q) = %v, want %v", cfg, got, want)
		}
	}
}

// A config that lists the realm but doesn't match config.v1 isn't read for its
// sources (SEC-006): the tip prints.
func TestRealmInitTipWhenConfigInvalid(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".strspc"), 0o755); err != nil {
		t.Fatal(err)
	}
	// No scope: config.v1 requires one.
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "config.yaml"), []byte("rules:\n  - source: ./rules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", "rules")
	if err != nil {
		t.Fatalf("unexpected error: %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Tip: Add this under")
}

// A source's spaces are part of its path: " rules " is that directory.
func TestConfigReferencesKeepsSpaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows drops trailing spaces from a path")
	}
	root := t.TempDir()
	if !configReferences([]byte("rules:\n  - source: \" rules \"\n"), root, filepath.Join(root, " rules ")) {
		t.Error("\" rules \" names the directory \" rules \"")
	}
}
