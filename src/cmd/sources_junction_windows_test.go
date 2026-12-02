//go:build windows

package cmd

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// makeJunction makes link a junction (a mount point) to target, an absolute
// directory, through the Windows API: no shell, no mklink.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Mkdir(link, 0o755); err != nil {
		t.Fatal(err)
	}
	sub := utf16.Encode([]rune(`\??\` + target))
	printName := utf16.Encode([]rune(target))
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
