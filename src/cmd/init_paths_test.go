package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// linkTo makes path a symbolic link to target, or skips t where links can't
// be made (Windows without the privilege).
func linkTo(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("can't make a symbolic link here: %v", err)
	}
}

// writeInitTestFile writes body to path, creating its directory.
func writeInitTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// init writes its files as ci init and skill do: never through a link below
// the project directory, with or without --force, and leaves what such a
// link points at alone.
func TestInitWritesOnlyInsideTheProject(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, dir, outside string)
		force bool
	}{
		{"config.yaml is a link", func(t *testing.T, dir, outside string) {
			linkTo(t, filepath.Join(outside, "file"), filepath.Join(dir, ".strspc", "config.yaml"))
		}, true},
		{".strspc/.gitignore is a link", func(t *testing.T, dir, outside string) {
			writeInitTestFile(t, filepath.Join(dir, ".strspc", "config.yaml"), "rules: []\n")
			linkTo(t, filepath.Join(outside, "file"), filepath.Join(dir, ".strspc", ".gitignore"))
		}, true},
		{".strspc is a link, --force", func(t *testing.T, dir, outside string) {
			linkTo(t, outside, filepath.Join(dir, ".strspc"))
		}, true},
		{".strspc is a link", func(t *testing.T, dir, outside string) {
			linkTo(t, outside, filepath.Join(dir, ".strspc"))
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, outside := t.TempDir(), t.TempDir()
			writeInitTestFile(t, filepath.Join(outside, "file"), "kept\n")
			tt.setup(t, dir, outside)
			args := []string{"init", dir}
			if tt.force {
				args = append(args, "--force")
			}
			_, err := testutil.ExecuteCommand(NewRootCmd(), args...)
			if err == nil {
				t.Fatal("init succeeded, want a refusal")
			}
			if tt.force {
				testutil.AssertContains(t, err.Error(), "symlink")
			} else {
				testutil.AssertContains(t, err.Error(), "use --force")
			}
			if got := readBytes(t, filepath.Join(outside, "file")); got != "kept\n" {
				t.Errorf("the file outside the project changed: %q", got)
			}
			for _, name := range []string{"config.yaml", ".gitignore"} {
				if _, err := os.Stat(filepath.Join(outside, name)); err == nil {
					t.Errorf("%s written outside the project", name)
				}
			}
		})
	}
}

// The .gitignore entry is appended only to a regular .gitignore in the
// project: a link is left alone with a warning, and init still succeeds.
func TestInitGitignoreAppendStaysInTheProject(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "init", true: "init --force"}[force], func(t *testing.T) {
			dir, outside := t.TempDir(), t.TempDir()
			writeInitTestFile(t, filepath.Join(outside, "file"), "kept\n")
			linkTo(t, filepath.Join(outside, "file"), filepath.Join(dir, ".gitignore"))
			var stderr bytes.Buffer
			cmd := NewRootCmd()
			cmd.SetOut(io.Discard)
			cmd.SetErr(&stderr)
			args := []string{"init", dir}
			if force {
				args = append(args, "--force")
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			testutil.AssertContains(t, stderr.String(), "could not update .gitignore")
			testutil.AssertContains(t, stderr.String(), "symlink")
			if got := readBytes(t, filepath.Join(outside, "file")); got != "kept\n" {
				t.Errorf("the file outside the project changed: %q", got)
			}
			if _, err := os.Stat(filepath.Join(dir, ".strspc", "config.yaml")); err != nil {
				t.Errorf("config.yaml not written: %v", err)
			}
		})
	}
}

// --force still replaces the files of an existing .strspc/, and a regular
// .gitignore still gets the entry.
func TestInitForceReplacesRegularFiles(t *testing.T) {
	dir := t.TempDir()
	writeInitTestFile(t, filepath.Join(dir, ".strspc", "config.yaml"), "old\n")
	writeInitTestFile(t, filepath.Join(dir, ".strspc", ".gitignore"), "old\n")
	writeInitTestFile(t, filepath.Join(dir, ".gitignore"), "node_modules/\n")
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "init", dir, "--force"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := readBytes(t, filepath.Join(dir, ".strspc", "config.yaml")); !strings.Contains(got, "rules:") {
		t.Errorf("config.yaml not replaced: %q", got)
	}
	if got := readBytes(t, filepath.Join(dir, ".strspc", ".gitignore")); got != strspcGitignore {
		t.Errorf(".strspc/.gitignore not replaced: %q", got)
	}
	if got := readBytes(t, filepath.Join(dir, ".gitignore")); got != "node_modules/\n.strspc/cache.db\n" {
		t.Errorf(".gitignore = %q", got)
	}
}

// A .gitignore that isn't a regular file, or is too large, is left alone
// with a warning.
func TestInitGitignoreOnlyRegularFiles(t *testing.T) {
	t.Run("a directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".gitignore"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := appendGitignore(dir); err == nil {
			t.Error("appended to a directory")
		}
	})
	t.Run("too large", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, ".gitignore"), strings.Repeat("x", maxGitignoreSize+1))
		if err := appendGitignore(dir); err == nil || !strings.Contains(err.Error(), "larger than") {
			t.Errorf("got %v, want a size refusal", err)
		}
	})
}

// Without --force, a file of .strspc/ that is there by the time init writes
// is refused and left as it is, not replaced.
func TestInitWithoutForceKeepsAFileThatAppeared(t *testing.T) {
	for _, name := range []string{"config.yaml", ".gitignore"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ".strspc", name)
			writeInitTestFile(t, path, "theirs\n")
			err := writeInitFiles(dir, defaultEvalProvider, false)
			if err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Fatalf("got %v, want a refusal", err)
			}
			if got := readBytes(t, path); got != "theirs\n" {
				t.Errorf("%s replaced: %q", name, got)
			}
			if err := writeInitFiles(dir, defaultEvalProvider, true); err != nil {
				t.Errorf("with --force: %v", err)
			}
		})
	}
}

// Only a .gitignore that isn't there means nothing to do: one that can't be
// looked at is an error, which init prints as its .gitignore warning.
func TestInitGitignoreLookupError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the current user cannot search")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	err := appendGitignore(dir)
	if err == nil || !strings.Contains(err.Error(), "looking at .gitignore") {
		t.Errorf("got %v, want the lookup error", err)
	}
}
