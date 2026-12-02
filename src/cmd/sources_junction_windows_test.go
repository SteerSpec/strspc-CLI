//go:build windows

package cmd

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// makeJunction makes link a junction (a mount point) to target, an absolute
// directory, through the Windows API: no shell, no mklink.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	makeJunctionRaw(t, link, `\??\`+target, target)
}

// makeJunctionRaw makes link a junction whose substitute and print names are
// as given, so a test can store a target strspc must refuse.
func makeJunctionRaw(t *testing.T, link, substitute, printed string) {
	t.Helper()
	if err := os.Mkdir(link, 0o755); err != nil {
		t.Fatal(err)
	}
	sub := utf16.Encode([]rune(substitute))
	printName := utf16.Encode([]rune(printed))
	names := append(append(append(sub, 0), printName...), 0)
	var b bytes.Buffer
	for _, v := range []any{
		uint32(windows.IO_REPARSE_TAG_MOUNT_POINT),
		uint16(8 + 2*len(names)), // the mount point data: four offsets and lengths, then names
		uint16(0),
		uint16(0), uint16(2 * len(sub)), // substitute name
		uint16(2 * (len(sub) + 1)), uint16(2 * len(printName)), // print name
		names,
	} {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	p, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	data := b.Bytes()
	var n uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &n, nil); err != nil {
		t.Fatalf("making the junction %s: %v", link, err)
	}
}

// Junctions and links whose target is outside the repository, a volume
// GUID, or rooted are refused, never listed as inside.
func TestSourcesLocalOddLinkTargets(t *testing.T) {
	dir := setupSourcesProject(t)
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(name string) {
		t.Helper()
		l := &sourceLister{root: root, given: dir, seen: map[string]bool{}}
		if err := l.addLinksUnder(filepath.Join(dir, "rules")); err == nil {
			t.Errorf("%s: accepted: %+v", name, l.paths)
		}
		if err := os.Remove(filepath.Join(dir, "rules", name)); err != nil {
			t.Fatal(err)
		}
	}

	// The root of the repository's drive.
	drive := filepath.VolumeName(root) + `\`
	makeJunction(t, filepath.Join(dir, "rules", "drive"), drive)
	refused("drive")

	// A volume GUID path.
	vol := make([]uint16, 64)
	if p, err := windows.UTF16PtrFromString(drive); err == nil && windows.GetVolumeNameForVolumeMountPoint(p, &vol[0], uint32(len(vol))) == nil {
		guid := windows.UTF16ToString(vol) // \\?\Volume{...}\
		makeJunctionRaw(t, filepath.Join(dir, "rules", "guid"), `\??\`+strings.TrimPrefix(guid, `\\?\`), guid)
		refused("guid")
	} else {
		t.Log("no volume GUID for the drive")
	}

	// A symbolic link with a rooted target.
	if err := os.Symlink(`\Windows`, filepath.Join(dir, "rules", "rooted")); err != nil {
		t.Logf("no symbolic link: %v", err)
	} else {
		refused("rooted")
	}
}
