//go:build !windows

package cliupdate

import "os"

func replaceExecutable(stagedPath, targetPath string, mode os.FileMode) error {
	if err := os.Chmod(stagedPath, mode); err != nil {
		return err
	}
	return os.Rename(stagedPath, targetPath)
}
