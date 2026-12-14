package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-manager/src/entity"
)

// gitBlobRepo returns a repository with one commit holding a.txt, and the
// SHAs of that blob and of the commit's tree.
func gitBlobRepo(t *testing.T) (dir, blobSHA, treeSHA string) {
	t.Helper()
	dir = makeGitRepo(t, "a.txt", []byte("hello\n"), []byte("hello\n"))
	out, err := gitOutput(dir, "rev-parse", "HEAD:a.txt", "HEAD^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	shas := strings.Fields(string(out))
	if len(shas) != 2 {
		t.Fatalf("rev-parse: %q", out)
	}
	return dir, shas[0], shas[1]
}

func TestBaseTreeBlob(t *testing.T) {
	dir, blobSHA, _ := gitBlobRepo(t)
	tree := &baseTree{repoDir: dir, blobs: map[string][]byte{"cached": []byte("kept")}}

	if got, err := tree.blob("cached"); err != nil || string(got) != "kept" {
		t.Errorf("cached blob = %q, %v", got, err)
	}
	got, err := tree.blob(blobSHA)
	if err != nil || string(got) != "hello\n" {
		t.Fatalf("blob = %q, %v", got, err)
	}
	if string(tree.blobs[blobSHA]) != "hello\n" {
		t.Error("the blob read wasn't cached")
	}
	if _, err := tree.blob(strings.Repeat("0", len(blobSHA))); err == nil {
		t.Error("a blob the repository doesn't hold was read")
	}
}

func TestReadBlobsRefuses(t *testing.T) {
	dir, blobSHA, treeSHA := gitBlobRepo(t)
	if got, err := readBlobs([]string{blobSHA, blobSHA}, dir); err != nil || string(got[blobSHA]) != "hello\n" {
		t.Fatalf("readBlobs = %q, %v", got, err)
	}
	tests := []struct {
		name string
		shas []string
		dir  string
		want string
	}{
		{"not a repository", []string{blobSHA}, t.TempDir(), "cat-file --batch"},
		{"missing object", []string{strings.Repeat("0", len(blobSHA))}, dir, "cat-file --batch"},
		{"a tree", []string{treeSHA}, dir, "not a blob"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := readBlobs(tt.shas, tt.dir); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestWriteBaseTreeRefuses(t *testing.T) {
	dir, blobSHA, _ := gitBlobRepo(t)
	tests := []struct {
		name string
		base map[string]baseEntry
		ref  string
		want error
		msg  string
	}{
		{"unknown ref", nil, "no-such-ref", nil, "listing the manifests"},
		{"submodule", map[string]baseEntry{"mod": {mode: "160000", kind: "commit", sha: blobSHA}}, "HEAD", errDiffSubmodule, ""},
		{"linked manifest", map[string]baseEntry{"realm.json": {mode: "120000", kind: "blob", sha: blobSHA}}, "HEAD", errDiffLink, ""},
		{"unreadable blob", map[string]baseEntry{"x.json": {mode: "100644", kind: "blob", sha: strings.Repeat("0", len(blobSHA))}}, "HEAD", nil, "reading the base tree"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree, err := writeBaseTree(tt.base, tt.ref, ".", dir)
			if err == nil {
				tree.close()
				t.Fatal("writeBaseTree succeeded")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if !strings.Contains(err.Error(), tt.msg) {
				t.Errorf("error = %v, want it to contain %q", err, tt.msg)
			}
		})
	}
}

// A linked realm.json outside the compared path is recorded, not refused.
func TestWriteBaseTreeRecordsLinkedManifestElsewhere(t *testing.T) {
	dir, blobSHA, _ := gitBlobRepo(t)
	base := map[string]baseEntry{"other/realm.json": {mode: "120000", kind: "blob", sha: blobSHA}}
	tree, err := writeBaseTree(base, "HEAD", "rules", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.close()
	if len(tree.linked) != 1 || tree.linked[0] != "other" {
		t.Errorf("linked = %q, want [other]", tree.linked)
	}
}

func TestWriteAndClose(t *testing.T) {
	p := filepath.Join(t.TempDir(), "out.txt")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAndClose(f, "content"); err != nil {
		t.Fatal(err)
	}
	if got := readBytes(t, p); got != "content" {
		t.Errorf("file = %q", got)
	}

	ro, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAndClose(ro, "more"); err == nil || !strings.Contains(err.Error(), "writing") {
		t.Errorf("writing to a read-only file: %v", err)
	}
	if _, err := ro.Stat(); err == nil {
		t.Error("the file was left open after the failed write")
	}
}

func TestShown(t *testing.T) {
	if got := shown(""); got != "(none)" {
		t.Errorf("shown(\"\") = %q", got)
	}
	if got := shown("main"); got != "main" {
		t.Errorf("shown(main) = %q", got)
	}
}

func TestRealmLabel(t *testing.T) {
	if got := realmLabel(nil); got != "(none)" {
		t.Errorf("realmLabel(nil) = %q", got)
	}
	rf := &entity.RealmFile{}
	rf.Realm.ID = "com.example.app"
	if got := realmLabel(rf); got != "com.example.app" {
		t.Errorf("realmLabel = %q", got)
	}
}

func TestNewSchemaValidatorNilContext(t *testing.T) {
	//nolint:staticcheck // the nil context is what is tested
	if v := newSchemaValidator(nil); v.ctx == nil {
		t.Error("a nil context was kept")
	}
}

func TestSchemaValidatorMissingManifest(t *testing.T) {
	dir := t.TempDir()
	if err := newSchemaValidator(t.Context()).validateManifestIn(dir); err == nil || !strings.Contains(err.Error(), "realm.json") {
		t.Errorf("validateManifestIn: %v", err)
	}
}

func TestLoadValidatedEntityDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "E.json")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadValidatedEntity(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "reading entity file") {
		t.Errorf("loadValidatedEntity: %v", err)
	}
}

func TestReadBelow(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "small", "abc")
	writeFile(t, dir, "big", strings.Repeat("x", 20))
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	if got, err := readBelow(root, "small", 10); err != nil || string(got) != "abc" {
		t.Errorf("readBelow = %q, %v", got, err)
	}
	for name, want := range map[string]string{"missing": "", "sub": "not a regular file", "big": "larger than 10 bytes"} {
		if _, err := readBelow(root, name, 10); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want it to contain %q", name, err, want)
		}
	}
}

func TestAddLinksAtRefuses(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "plain", "x")
	linkTo(t, filepath.Join(dir, "gone"), filepath.Join(dir, "dangling"))
	l := &sourceLister{root: dir, given: dir, seen: map[string]bool{}}

	if err := l.addLinksAt("plain", maxLinkHops+1); err == nil || !strings.Contains(err.Error(), "links") {
		t.Errorf("too many hops: %v", err)
	}
	if err := l.addLinksAt("missing", 0); err == nil || !strings.Contains(err.Error(), "looking at") {
		t.Errorf("a missing path: %v", err)
	}
	if err := l.addLinksAt("dangling", 0); err == nil || !strings.Contains(err.Error(), "following the link") {
		t.Errorf("a dangling link: %v", err)
	}
}

func TestLinkTargetRefuses(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "plain", "x")
	linkTo(t, filepath.Join(dir, "gone"), filepath.Join(dir, "dangling"))
	for _, name := range []string{"plain", "dangling"} {
		if _, err := linkTarget(filepath.Join(dir, name)); err == nil {
			t.Errorf("linkTarget(%s) succeeded", name)
		}
	}
}

func TestExistingTriageWithoutConfig(t *testing.T) {
	if tc, err := existingTriage(t.Context(), t.TempDir()); tc != nil || err != nil {
		t.Errorf("existingTriage = %v, %v, want nothing", tc, err)
	}
}

func TestExistingTriageUnreadableConfig(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes don't make the file unreadable here")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".strspc"), "config.yaml", "version: 1\n")
	p := filepath.Join(dir, ".strspc", "config.yaml")
	if err := os.Chmod(p, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	if _, err := existingTriage(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "to keep its evaluator.triage") {
		t.Errorf("existingTriage: %v", err)
	}
}

func TestWithTriageBlockModel(t *testing.T) {
	got := withTriageBlock("evaluator:\n\n# Local cache settings\n", &triageConfig{Model: " small "})
	if !strings.Contains(got, "    model: small\n") {
		t.Errorf("withTriageBlock = %q", got)
	}
}

func TestAddProbeRefuses(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "file", "x")
	writeFile(t, filepath.Join(dir, "dup"), "realm.json", `{"realm": {}, "realm": {}}`)
	if err := os.MkdirAll(filepath.Join(dir, "isdir", "realm.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, path, want string }{
		{"below a file", filepath.Join(dir, "file", "realm.json"), sourceKindParent},
		{"a directory", filepath.Join(dir, "isdir", "realm.json"), "reading"},
		{"duplicate keys", filepath.Join(dir, "dup", "realm.json"), "dup/realm.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "below a file" && runtime.GOOS == "windows" {
				t.Skip("Windows reports a path below a file as not found")
			}
			l := &sourceLister{root: dir, given: dir, seen: map[string]bool{}}
			if err := l.addProbe(tt.path, "test"); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
	l := &sourceLister{root: dir, given: dir, seen: map[string]bool{}}
	if err := l.addProbe(filepath.Join(dir, "none", "realm.json"), "test"); err != nil {
		t.Errorf("a missing manifest: %v", err)
	}
}
