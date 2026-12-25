// Package backupfile provides prefix-scoped retention helpers for SQLite backup snapshots.
package backupfile

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PruneByPrefix retains the newest keep `.db` files in dir matching prefix (by ModTime desc)
// and deletes older matching files. Files with other prefixes or extensions are left untouched.
func PruneByPrefix(dir, prefix string, keep int) {
	if keep <= 0 || strings.TrimSpace(dir) == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type fileEntry struct {
		name string
		mod  time.Time
	}
	var files []fileEntry
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileEntry{name: name, mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].mod.Equal(files[j].mod) {
			return files[i].mod.After(files[j].mod)
		}
		return files[i].name > files[j].name
	})
	for i := keep; i < len(files); i++ {
		_ = os.Remove(filepath.Join(dir, files[i].name))
	}
}
