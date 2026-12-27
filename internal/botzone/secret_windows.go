//go:build windows

package botzone

import (
	"bytes"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const sessionName = "botzone.dpapi"

const KeySuffix = ".dpapi"

func stateRoot() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return ""
	}
	return base + "\\CrystaSkills"
}

func Redirected() bool {
	return strings.Contains(strings.ToLower(os.Getenv("LOCALAPPDATA")), "#!sandbox.")
}

// Windows uses per-user DPAPI protection. Reject known reparse points
// so a credentials path cannot silently redirect through a junction.
func ownerOnly(info os.FileInfo, dir bool) bool {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func openPrivate(path string) (*os.File, error) { return os.Open(path) }

func Protect(data []byte, decrypt bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, Invalid("Empty protected data.")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, Invalid("Cannot access the saved session. Sign in again.")
	}
	// Copy the result before returning the DPAPI buffer to Windows.
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}
