package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// filler is over 8000 bytes of text, so a NUL byte after it is beyond what
// git searches to call a file binary.
var filler = strings.Repeat("// a line of ordinary text\n", 320)

// newNULRepo commits files and returns the repository.
func newNULRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if len(filler) <= gitBinaryProbe {
		t.Fatalf("filler is %d bytes, not over %d", len(filler), gitBinaryProbe)
	}
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	for name, content := range files {
		writeFile(t, dir, name, content)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	return dir
}

// diffOf returns the diff of dir from the working tree against HEAD, or of
// the index when staged (after staging everything).
func diffOf(t *testing.T, dir string, staged bool) string {
	t.Helper()
	src := diffSource{Kind: diffFromHead}
	if staged {
		gitRun(t, dir, "add", "-A")
		src = diffSource{Kind: diffFromStaged}
	}
	diff, err := collectDiff(context.Background(), dir, ".", src)
	if err != nil {
		t.Fatal(err)
	}
	return diff
}

func sourceName(staged bool) string {
	if staged {
		return "staged"
	}
	return "head"
}

// assertText fails unless diff shows each of lines and holds no NUL byte.
func assertText(t *testing.T, diff string, lines ...string) {
	t.Helper()
	if strings.Contains(diff, "\x00") || strings.Contains(diff, "Binary files differ") {
		t.Errorf("want text, with no NUL byte:\n%q", diff)
	}
	for _, l := range lines {
		if !strings.Contains(diff, l) {
			t.Errorf("want %q in:\n%q", l, diff)
		}
	}
}

// assertBinary fails unless diff reports header's file as binary, with none
// of its bytes.
func assertBinary(t *testing.T, diff, header string) {
	t.Helper()
	if strings.Contains(diff, "\x00") || strings.Contains(diff, `\0`) || !strings.Contains(diff, header) ||
		!strings.Contains(diff, "Binary files differ") || strings.Contains(diff, "\n@@") {
		t.Errorf("want %s reported as binary:\n%q", header, diff)
	}
}

// A text file whose NUL byte comes after the first 8000 bytes is text to
// git: its changed lines reach the diff, the NUL byte written as \0, also
// with a byte that isn't UTF-8 and with a -diff attribute.
func TestCollectDiffLateNULStaysText(t *testing.T) {
	cases := []struct {
		name, attrs, tail string
	}{
		{"utf8", "", "func Late() {}\n// \x00\n"},
		{"latin1", "", "func Late() {} // caf\xe9\n// \x00\n"},
		{"latin1 -diff", "*.go -diff\n", "func Late() {} // caf\xe9\n// \x00\n"},
	}
	for _, tc := range cases {
		for _, staged := range []bool{false, true} {
			t.Run(tc.name+" "+sourceName(staged), func(t *testing.T) {
				files := map[string]string{"a.go": "package a\n" + filler}
				if tc.attrs != "" {
					files[".gitattributes"] = tc.attrs
				}
				dir := newNULRepo(t, files)
				writeFile(t, dir, "a.go", "package a\n"+filler+tc.tail)
				assertText(t, diffOf(t, dir, staged), "+func Late() {}", `+// \0`)
			})
		}
	}
}

// A NUL byte in the first 8000 bytes makes git call a file binary; the
// section stays text when its lines are valid UTF-8, and is reported as
// binary when one isn't. A NUL byte at offset 7999 counts, one at 8000
// doesn't.
func TestCollectDiffEarlyNUL(t *testing.T) {
	early := strings.Repeat("a", gitBinaryProbe-1)
	cases := []struct {
		name, before, after string
		binary              bool
	}{
		{"utf8", "x\x00\nline\n", "x\x00\nline\nmore\n", false},
		{"binary", "\xff\x00\x01bin\n", "\xff\x00\x02bin\n", true},
		{"offset 7999", early + "\x00\xff\n", early + "\x00\xff\nmore\n", true},
		{"offset 8000", early + "a\x00\xff\n", early + "a\x00\xff\nmore\n", false},
	}
	for _, tc := range cases {
		for _, staged := range []bool{false, true} {
			t.Run(tc.name+" "+sourceName(staged), func(t *testing.T) {
				dir := newNULRepo(t, map[string]string{"f.dat": tc.before})
				writeFile(t, dir, "f.dat", tc.after)
				diff := diffOf(t, dir, staged)
				if tc.binary {
					assertBinary(t, diff, "diff --git a/f.dat b/f.dat")
					return
				}
				assertText(t, diff, "+more", `\0`)
			})
		}
	}
}

// An added binary file is reported as binary: staged, from its blob; in
// the working tree, where its content is in no blob, from the file itself,
// a quoted path included. An added text file with a late NUL byte stays
// text. A deleted file is not in the diff at all.
func TestCollectDiffAddedAndDeletedNUL(t *testing.T) {
	for _, name := range []string{"new.bin", "é.bin"} {
		t.Run("worktree "+name, func(t *testing.T) {
			dir := newNULRepo(t, map[string]string{"keep.txt": "keep\n"})
			writeFile(t, dir, name, "placeholder\n")
			gitRun(t, dir, "add", name) // the working tree content below is in no blob
			writeFile(t, dir, name, "\xff\x00data\n")
			diff := diffOf(t, dir, false)
			assertBinary(t, diff, "new file mode")
			if !strings.Contains(diff, name) && !strings.Contains(diff, `\303\251.bin`) {
				t.Errorf("%s is not in the diff:\n%q", name, diff)
			}
		})
	}
	t.Run("staged", func(t *testing.T) {
		dir := newNULRepo(t, map[string]string{"keep.txt": "keep\n"})
		writeFile(t, dir, "new.bin", "\xff\x00data\n")
		assertBinary(t, diffOf(t, dir, true), "diff --git a/new.bin b/new.bin")
	})
	t.Run("late NUL", func(t *testing.T) {
		dir := newNULRepo(t, map[string]string{"keep.txt": "keep\n"})
		writeFile(t, dir, "new.go", "package n\n"+filler+"func New() {} // caf\xe9\n// \x00\n")
		gitRun(t, dir, "add", "-N", "new.go")
		assertText(t, diffOf(t, dir, false), "+func New() {}", `+// \0`)
	})
	t.Run("deleted", func(t *testing.T) {
		dir := newNULRepo(t, map[string]string{"gone.bin": "\xff\x00data\n", "keep.txt": "keep\n"})
		if err := os.Remove(filepath.Join(dir, "gone.bin")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, "keep.txt", "keep\nmore\n")
		diff := diffOf(t, dir, false)
		if strings.Contains(diff, "gone.bin") || !strings.Contains(diff, "+more") {
			t.Errorf("want keep.txt only:\n%q", diff)
		}
	})
}

// A renamed binary file is reported as binary, from its pre-image blob.
func TestCollectDiffRenamedBinary(t *testing.T) {
	bin := "\xff\x00" + strings.Repeat("binary data\n", 40)
	dir := newNULRepo(t, map[string]string{"old.bin": bin})
	gitRun(t, dir, "mv", "old.bin", "new.bin")
	writeFile(t, dir, "new.bin", "\xff\x00!"+bin[2:])
	diff := diffOf(t, dir, true)
	if !strings.Contains(diff, "rename to new.bin") {
		t.Fatalf("no rename:\n%q", diff)
	}
	assertBinary(t, diff, "new.bin")
}

// A side that can't be read counts as holding no NUL byte: an unknown
// object, a section with no index line, and a working tree path that is
// missing, a directory, reached through a symbolic link or outside any
// repository. A readable working tree file with an early NUL byte counts.
func TestGitCallsBinarySides(t *testing.T) {
	dir := newNULRepo(t, map[string]string{"keep.txt": "keep\n"})
	writeFile(t, dir, "real.bin", "\xff\x00data\n")
	writeFile(t, dir, "sub/real.bin", "\xff\x00data\n")
	section := func(index, p string) string {
		return "diff --git a/" + p + " b/" + p + "\n" + index + "--- /dev/null\n+++ b/" + p + "\n@@ -0,0 +1 @@\n+\xff\x00\n"
	}
	added := "new file mode 100644\nindex 0000000..1234567\n"
	ctx := context.Background()
	worktree := diffSides{ctx: ctx, repoDir: dir}
	cases := []struct {
		name  string
		sides diffSides
		sec   string
		want  bool
	}{
		{"working tree file", worktree, section(added, "real.bin"), true},
		{"unknown object staged", diffSides{ctx: ctx, repoDir: dir, staged: true}, section("index deadbee..cafef00\n", "real.bin"), false},
		{"no index line", worktree, section("", "real.bin"), false},
		{"index not hex", worktree, section("index zz..yy\n", "real.bin"), false},
		{"index empty id", worktree, section("index ..1234567\n", "real.bin"), false},
		{"missing file", worktree, section(added, "none.bin"), false},
		{"directory", worktree, section(added, "sub"), false},
		{"no path", worktree, "diff --git a/x b/y\n" + added + "@@ -0,0 +1 @@\n+\xff\x00\n", false},
		{"no repository", diffSides{ctx: ctx, repoDir: filepath.Join(dir, "none")}, section(added, "real.bin"), false},
	}
	if err := os.Symlink("sub", filepath.Join(dir, "link")); err == nil {
		cases = append(cases, struct {
			name  string
			sides diffSides
			sec   string
			want  bool
		}{"through a symbolic link", worktree, section(added, "link/real.bin"), false})
	} else {
		t.Logf("no symbolic link: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.sides.gitCallsBinary(tc.sec); got != tc.want {
				t.Errorf("gitCallsBinary = %v, want %v", got, tc.want)
			}
			out := binarySectionsAsBinary(tc.sec, tc.sides)
			if got := strings.Contains(out, "Binary files differ"); got != tc.want {
				t.Errorf("reported binary = %v, want %v:\n%q", got, tc.want, out)
			}
		})
	}
}
