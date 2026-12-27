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

// stateRoot locates the shared CrystaSkills directory under LOCALAPPDATA and returns
// an empty path when the variable is unset.
func stateRoot() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return ""
	}
	return base + "\\CrystaSkills"
}

// Redirected detects the Windows sandbox marker in LOCALAPPDATA so commands can avoid
// losing sight of existing operation records.
func Redirected() bool {
	return strings.Contains(strings.ToLower(os.Getenv("LOCALAPPDATA")), "#!sandbox.")
}

// ownerOnly rejects known Windows reparse points such as directory junctions.
// Per-user DPAPI protects the stored contents.
func ownerOnly(info os.FileInfo, dir bool) bool {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

// openPrivate opens the Windows file so ReadSecret can compare its identity with the
// file inspected before opening.
func openPrivate(path string) (*os.File, error) { return os.Open(path) }

// Protect uses Windows DPAPI to encrypt or decrypt data for the current user
// without displaying a prompt.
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
