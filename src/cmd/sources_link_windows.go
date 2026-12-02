//go:build windows

package cmd

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
)

// linkFinalPath returns the path the system opens through link, a link or
// junction: the final path of a handle opened through it. Only a path on a
// drive is returned; a UNC or volume path is an error.
func linkFinalPath(link string) (string, error) {
	p, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // FILE_NAME_NORMALIZED | VOLUME_NAME_DOS, both 0
	if err != nil {
		return "", err
	}
	if int(n) >= len(buf) {
		return "", fmt.Errorf("the final path of %s is too long", link)
	}
	final := windows.UTF16ToString(buf[:n])
	if strings.HasPrefix(final, `\\?\UNC\`) {
		return "", fmt.Errorf("%s opens a UNC path, %s", link, final)
	}
	final = strings.TrimPrefix(final, `\\?\`)
	if !isDriveAbsolute(final) {
		return "", fmt.Errorf("%s opens %s, which isn't a path on a drive", link, final)
	}
	return final, nil
}
