//go:build unix

package main

import (
	"os"
	"syscall"
)

func syncOwnershipFromParent(parentDir, targetPath string) {
	info, err := os.Stat(parentDir)
	if err != nil {
		return
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	_ = os.Chown(targetPath, int(st.Uid), int(st.Gid))
}
