//go:build unix

package gitops

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func configureGracefulCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
}

func inspectGCPIDProcess(pid int) gcPIDStatus {
	if pid <= 0 {
		return gcPIDDead
	}
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return gcPIDDead
	}
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return gcPIDLiveUnknown
	}
	raw, readErr := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				return gcPIDDead
			}
		}
		return gcPIDLiveUnknown
	}
	return classifyProcCmdline(raw)
}

func classifyProcCmdline(raw []byte) gcPIDStatus {
	parts := bytes.Split(raw, []byte{0})
	if len(parts) == 0 || len(parts[0]) == 0 {
		return gcPIDNotGit
	}
	base := strings.ToLower(filepath.Base(string(parts[0])))
	if base == "git" || strings.HasPrefix(base, "git-") {
		return gcPIDLiveGit
	}
	return gcPIDNotGit
}
