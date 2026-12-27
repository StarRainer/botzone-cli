//go:build !windows

package engine

import (
	"bytes"
	"encoding/binary"
	"os/exec"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

func validExecutable(path string, header []byte) bool {
	if unix.Access(path, unix.X_OK) != nil {
		return false
	}
	if bytes.HasPrefix(header, []byte("#!")) {
		args := bytes.Fields(header[2:])
		return len(args) > 0 && !bytes.ContainsRune(header, '\r') && unix.Access(string(args[0]), unix.X_OK) == nil
	}
	if runtime.GOOS == "darwin" {
		if len(header) < 4 {
			return false
		}
		for _, n := range []uint32{binary.BigEndian.Uint32(header), binary.LittleEndian.Uint32(header)} {
			switch n {
			case 0xfeedface, 0xfeedfacf, 0xcafebabe, 0xcafebabf:
				return true
			}
		}
		return false
	}
	return bytes.HasPrefix(header, []byte("\x7fELF"))
}
func startGroup(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if e := cmd.Start(); e != nil {
		return nil, e
	}
	return func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, nil
}
