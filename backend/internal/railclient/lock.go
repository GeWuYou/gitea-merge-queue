package railclient

import (
	"os"
	"path/filepath"
	"sync"
)

var (
	inProcLockMu sync.Mutex
	inProcLocks  = make(map[string]*sync.Mutex)
)

func getInProcMutex(path string) *sync.Mutex {
	clean := filepath.Clean(path)
	inProcLockMu.Lock()
	defer inProcLockMu.Unlock()
	m, ok := inProcLocks[clean]
	if !ok {
		m = &sync.Mutex{}
		inProcLocks[clean] = m
	}
	return m
}

// withConfigLock serializes concurrent token refresh/config writes across both
// goroutines in the same process and separate mergerail CLI / MCP processes.
func withConfigLock(configPath string, fn func() error) error {
	if configPath == "" {
		return fn()
	}
	lockPath := filepath.Join(filepath.Dir(configPath), "config.lock")
	mu := getInProcMutex(lockPath)
	mu.Lock()
	defer mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // G304: opens local CLI config lockfile path
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	if err := lockFileExclusive(f); err != nil {
		return err
	}
	defer func() { _ = unlockFile(f) }()

	return fn()
}
