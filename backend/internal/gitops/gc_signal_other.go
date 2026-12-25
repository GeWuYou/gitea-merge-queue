//go:build !unix

package gitops

import (
	"os/exec"
	"time"
)

func configureGracefulCancel(cmd *exec.Cmd) {
	cmd.WaitDelay = 5 * time.Second
}

func inspectGCPIDProcess(pid int) gcPIDStatus {
	if pid <= 0 {
		return gcPIDDead
	}
	return gcPIDLiveUnknown
}
