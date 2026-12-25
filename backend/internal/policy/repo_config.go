package policy

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

var repoConfigFilePaths = []string{
	".mergerail.toml",
	".forgejo/merge-queue.toml",
	".gitea/merge-queue.toml",
}

type cachedRepoConfig struct {
	override  *domain.RepoOverride
	configErr string
	source    string
	expiresAt time.Time
}

type repoConfigCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	now     func() time.Time
	logger  *slog.Logger
	entries map[string]cachedRepoConfig
}

func newRepoConfigCache(ttl time.Duration) *repoConfigCache {
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	return &repoConfigCache{
		ttl:     ttl,
		now:     time.Now,
		logger:  slog.Default(),
		entries: make(map[string]cachedRepoConfig),
	}
}

func (c *repoConfigCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *repoConfigCache) log() *slog.Logger {
	if c.logger != nil {
		return c.logger
	}
	return slog.Default()
}

// Fetch reads optional in-repo policy config (.mergerail.toml, .forgejo/merge-queue.toml, or .gitea/merge-queue.toml)
// from the repository default branch with TTL caching.
// Transient fetch errors (5xx/network) serve any stale cached config without caching nil.
// Parse and validation errors are logged and recorded so RepoDiagnostic can surface them.
func (c *repoConfigCache) Fetch(ctx context.Context, client forge.Client, owner, repo, ref string) *domain.RepoOverride {
	if client == nil {
		return nil
	}
	key := strings.ToLower(owner + "/" + repo + "@" + ref)
	now := c.clock()

	c.mu.RLock()
	ent, hasCached := c.entries[key]
	c.mu.RUnlock()
	if hasCached && now.Before(ent.expiresAt) {
		return ent.override
	}

	var raw []byte
	var foundPath string
	var found bool
	for _, path := range repoConfigFilePaths {
		content, ok, err := client.GetFileContent(ctx, owner, repo, path, ref)
		if err != nil {
			c.log().Warn("fetch repo config failed; preserving stale cache if available",
				"repo", owner+"/"+repo, "path", path, "ref", ref, "error", err)
			if hasCached {
				return ent.override
			}
			return nil
		}
		if ok {
			raw = content
			foundPath = path
			found = true
			break
		}
	}
	if !found {
		c.store(key, cachedRepoConfig{override: nil, expiresAt: now.Add(c.ttl)})
		return nil
	}

	var parsed domain.RepoOverride
	md, err := toml.Decode(string(raw), &parsed)
	if err != nil {
		msg := fmt.Sprintf("invalid %s: %v", foundPath, err)
		c.log().Warn("parse repo config failed", "repo", owner+"/"+repo, "path", foundPath, "error", err)
		c.store(key, cachedRepoConfig{override: nil, configErr: msg, source: foundPath, expiresAt: now.Add(c.ttl)})
		return nil
	}
	if err := parsed.Validate(); err != nil {
		msg := fmt.Sprintf("invalid %s: %v", foundPath, err)
		c.log().Warn("validate repo config failed", "repo", owner+"/"+repo, "path", foundPath, "error", err)
		c.store(key, cachedRepoConfig{override: nil, configErr: msg, source: foundPath, expiresAt: now.Add(c.ttl)})
		return nil
	}
	if md.IsDefined("paused") {
		p := parsed.Paused
		parsed.PausedOverride = &p
	}
	parsed.RepoFullName = owner + "/" + repo
	c.store(key, cachedRepoConfig{override: &parsed, source: foundPath, expiresAt: now.Add(c.ttl)})
	return &parsed
}

// Peek returns a cached non-expired repo override without making any network requests.
func (c *repoConfigCache) Peek(owner, repo, ref string) *domain.RepoOverride {
	key := strings.ToLower(owner + "/" + repo + "@" + ref)
	now := c.clock()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if ent, ok := c.entries[key]; ok && now.Before(ent.expiresAt) {
		return ent.override
	}
	return nil
}

// ConfigError returns any non-expired parse/validation error recorded for the repo's TOML config.
func (c *repoConfigCache) ConfigError(owner, repo, ref string) string {
	key := strings.ToLower(owner + "/" + repo + "@" + ref)
	now := c.clock()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if ent, ok := c.entries[key]; ok && now.Before(ent.expiresAt) {
		return ent.configErr
	}
	return ""
}

func (c *repoConfigCache) store(key string, ent cachedRepoConfig) {
	c.mu.Lock()
	c.entries[key] = ent
	c.mu.Unlock()
}

func (c *repoConfigCache) InvalidateRepo(repoFullName string) {
	prefix := strings.ToLower(repoFullName) + "@"
	c.mu.Lock()
	for k := range c.entries {
		if strings.HasPrefix(k, prefix) {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}
