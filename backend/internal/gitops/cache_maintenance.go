package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultMaxCacheBytes caps total on-disk git-cache usage across repositories at 512 MiB.
const DefaultMaxCacheBytes int64 = 512 << 20

const (
	gcLooseThreshold          = 500
	gcPacksThreshold          = 8
	gcPrunePackableThreshold  = 200
	gcPostPruneLooseThreshold = 200
	gcCommandTimeout          = 120 * time.Second
	gcStalePIDMaxAge          = 15 * time.Minute
)

type gcPIDStatus int

const (
	gcPIDDead gcPIDStatus = iota
	gcPIDNotGit
	gcPIDLiveGit
	gcPIDLiveUnknown
)

// CacheMaintenanceResult summarizes one idle git-cache maintenance pass for a single repository.
type CacheMaintenanceResult struct {
	PrunedRefs  int
	LooseBefore int
	PacksBefore int
	RanGC       bool
}

// CacheDirEntry describes one repository directory inside the local git-cache root.
type CacheDirEntry struct {
	DirName   string
	SizeBytes int64
	ModTime   time.Time
}

// RepoCacheMaintainer prunes stale candidate refs, runs low-memory GC, and supports size-budget eviction.
type RepoCacheMaintainer interface {
	PruneRepoCache(ctx context.Context, owner, repo string, forceGC bool) (CacheMaintenanceResult, error)
	ListCacheDirs() ([]CacheDirEntry, error)
	RemoveCacheDir(dirName string) error
	SanitizedRepoDir(owner, repo string) string
}

var _ RepoCacheMaintainer = (*ExecBuilder)(nil)

// SanitizedRepoDir returns the canonical cache directory name for owner/repo.
func (b *ExecBuilder) SanitizedRepoDir(owner, repo string) string {
	return sanitizeRepoDir(owner, repo)
}

// RemoveCacheDir safely removes one direct child directory under baseDir.
func (b *ExecBuilder) RemoveCacheDir(dirName string) error {
	if b.baseDir == "" || strings.TrimSpace(dirName) == "" {
		return nil
	}
	if strings.ContainsAny(dirName, `/\`) || dirName == "." || dirName == ".." {
		return fmt.Errorf("gitops: refusing to remove invalid cache dir %q", dirName)
	}
	baseClean := filepath.Clean(b.baseDir)
	target := filepath.Join(baseClean, dirName)
	if filepath.Dir(target) != baseClean || target == baseClean {
		return fmt.Errorf("gitops: refusing to remove cache path outside base dir")
	}
	return os.RemoveAll(target)
}

// ListCacheDirs lists all repository cache directories sorted oldest-first (LRU order).
func (b *ExecBuilder) ListCacheDirs() ([]CacheDirEntry, error) {
	if b.baseDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(b.baseDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]CacheDirEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		fullPath := filepath.Join(b.baseDir, e.Name())
		sizeBytes := dirSizeBytes(fullPath)
		modTime := cacheDirModTime(fullPath, e)
		out = append(out, CacheDirEntry{
			DirName:   e.Name(),
			SizeBytes: sizeBytes,
			ModTime:   modTime,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.Before(out[j].ModTime)
		}
		return out[i].DirName < out[j].DirName
	})
	return out, nil
}

// PruneRepoCache cleans stale mq-batch-* branches and refs/mq/pr-* refs on an idle repo cache
// and runs low-memory bounded git gc when object/pack thresholds are exceeded or forceGC is true.
func (b *ExecBuilder) PruneRepoCache(ctx context.Context, owner, repo string, forceGC bool) (CacheMaintenanceResult, error) {
	var res CacheMaintenanceResult
	if b.baseDir == "" || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return res, nil
	}
	baseClean := filepath.Clean(b.baseDir)
	repoDir := filepath.Join(baseClean, sanitizeRepoDir(owner, repo))
	if filepath.Dir(repoDir) != baseClean || repoDir == baseClean {
		return res, fmt.Errorf("gitops: refusing to maintain cache path outside base dir")
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); errors.Is(err, os.ErrNotExist) {
		return res, nil
	}

	_, _ = b.runGit(ctx, repoDir, false, "merge", "--abort")
	_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard")
	_, _ = b.runGit(ctx, repoDir, false, "clean", "-fdx")

	// Detach HEAD onto refs/mq/base (or current HEAD) so stale mq-batch-* branches can be deleted.
	if _, err := b.runGit(ctx, repoDir, false, "checkout", "--detach", "refs/mq/base"); err != nil {
		_, _ = b.runGit(ctx, repoDir, false, "checkout", "--detach", "HEAD")
	}

	pruned, err := b.pruneStaleCacheRefs(ctx, repoDir)
	if err != nil {
		return res, err
	}
	res.PrunedRefs = pruned

	loose, packs, prunePackable := b.readCountObjects(ctx, repoDir)
	res.LooseBefore = loose
	res.PacksBefore = packs

	needGC := forceGC ||
		loose >= gcLooseThreshold ||
		packs >= gcPacksThreshold ||
		prunePackable >= gcPrunePackableThreshold ||
		(pruned > 0 && loose >= gcPostPruneLooseThreshold)
	if needGC {
		if err := b.runBoundedGC(ctx, repoDir); err != nil {
			return res, err
		}
		res.RanGC = true
	}
	return res, nil
}

func (b *ExecBuilder) pruneStaleCacheRefs(ctx context.Context, repoDir string) (int, error) {
	out, err := b.runGit(ctx, repoDir, false, "for-each-ref", "--format=%(refname)", "refs/heads/mq-batch-*", "refs/mq/pr-*")
	if err != nil {
		return 0, fmt.Errorf("list stale cache refs: %w", err)
	}
	if strings.TrimSpace(out) == "" {
		return 0, nil
	}
	var stdinBuf bytes.Buffer
	pruned := 0
	for _, line := range strings.Split(out, "\n") {
		ref := strings.TrimSpace(line)
		if ref == "" {
			continue
		}
		stdinBuf.WriteString("delete ")
		stdinBuf.WriteString(ref)
		stdinBuf.WriteByte('\n')
		pruned++
	}
	if pruned == 0 {
		return 0, nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, b.gitBin, "-c", "core.hooksPath=/dev/null", "update-ref", "--stdin") //nolint:gosec // G204: invokes configured git binary with explicit argv (no shell)
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = &stdinBuf
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("delete stale cache refs: %w: %s", err, truncateMsg(outBuf.String(), 200))
	}
	return pruned, nil
}

func (b *ExecBuilder) readCountObjects(ctx context.Context, repoDir string) (loose, packs, prunePackable int) {
	out, err := b.runGit(ctx, repoDir, false, "count-objects", "-v")
	if err != nil {
		return 0, 0, 0
	}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		n, convErr := strconv.Atoi(strings.TrimSpace(v))
		if convErr != nil {
			continue
		}
		switch strings.TrimSpace(k) {
		case "count":
			loose = n
		case "packs":
			packs = n
		case "prune-packable":
			prunePackable = n
		}
	}
	return loose, packs, prunePackable
}

func (b *ExecBuilder) runBoundedGC(ctx context.Context, repoDir string) error {
	_, _ = cleanStaleGCPID(repoDir, time.Now().UTC())

	runCtx, cancel := context.WithTimeout(ctx, gcCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, b.gitBin, //nolint:gosec // G204: invokes configured git binary with explicit argv (no shell)
		"-c", "core.hooksPath=/dev/null",
		"-c", "pack.windowMemory=32m",
		"-c", "pack.packSizeLimit=64m",
		"-c", "pack.threads=1",
		"-c", "gc.pruneExpire=now",
		"gc", "--prune=now",
	)
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	configureGracefulCancel(cmd)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git gc cache: %w: %s", err, truncateMsg(buf.String(), 240))
	}
	return nil
}

// cleanStaleGCPID removes a stale .git/gc.pid lock file left behind by an interrupted git gc.
// It handles container restarts and PID reuse by checking PID liveness, /proc/<pid>/cmdline on Linux,
// container hostname mismatch, and file modification age.
func cleanStaleGCPID(repoDir string, now time.Time) (bool, error) {
	pidPath := filepath.Join(repoDir, ".git", "gc.pid")
	info, err := os.Stat(pidPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw, err := os.ReadFile(pidPath) //nolint:gosec // G304: pidPath is filepath.Join(repoDir, ".git", "gc.pid") inside validated cache dir
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !isGCPIDStale(string(raw), info.ModTime(), now) {
		return false, nil
	}
	if err := os.Remove(pidPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, nil
}

func isGCPIDStale(content string, modTime, now time.Time) bool {
	fields := strings.Fields(content)
	if len(fields) == 0 {
		return true
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		return true
	}
	if pid == os.Getpid() {
		return true
	}
	if len(fields) >= 2 {
		if host, hostErr := os.Hostname(); hostErr == nil && host != "" && !strings.EqualFold(fields[1], host) {
			return true
		}
	}
	switch inspectGCPIDProcess(pid) {
	case gcPIDDead, gcPIDNotGit:
		return true
	case gcPIDLiveGit:
		return !modTime.IsZero() && now.Sub(modTime) > 12*time.Hour
	default:
		return !modTime.IsZero() && now.Sub(modTime) > gcStalePIDMaxAge
	}
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil //nolint:nilerr // best-effort size estimation skips transient/unreadable entries
		}
		if d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func cacheDirModTime(fullPath string, entry fs.DirEntry) time.Time {
	for _, rel := range []string{filepath.Join(".git", "FETCH_HEAD"), ".git"} {
		if info, err := os.Stat(filepath.Join(fullPath, rel)); err == nil {
			return info.ModTime()
		}
	}
	if info, err := entry.Info(); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}
