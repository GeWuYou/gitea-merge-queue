package policy

import (
	"context"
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
	expiresAt time.Time
}

type repoConfigCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	entries map[string]cachedRepoConfig
}

func newRepoConfigCache(ttl time.Duration) *repoConfigCache {
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	return &repoConfigCache{
		ttl:     ttl,
		entries: make(map[string]cachedRepoConfig),
	}
}

// Fetch reads optional in-repo policy config (.mergerail.toml, .forgejo/merge-queue.toml, or .gitea/merge-queue.toml)
// from the repository default branch with TTL caching.
func (c *repoConfigCache) Fetch(ctx context.Context, client forge.Client, owner, repo, ref string) *domain.RepoOverride {
	if client == nil {
		return nil
	}
	key := strings.ToLower(owner + "/" + repo + "@" + ref)
	now := time.Now()
	c.mu.RLock()
	if ent, ok := c.entries[key]; ok && now.Before(ent.expiresAt) {
		c.mu.RUnlock()
		return ent.override
	}
	c.mu.RUnlock()

	var raw []byte
	var found bool
	for _, path := range repoConfigFilePaths {
		content, ok, err := client.GetFileContent(ctx, owner, repo, path, ref)
		if err == nil && ok {
			raw = content
			found = true
			break
		}
	}
	if !found {
		c.store(key, nil, now.Add(c.ttl))
		return nil
	}
	var parsed domain.RepoOverride
	if err := toml.Unmarshal(raw, &parsed); err != nil {
		c.store(key, nil, now.Add(c.ttl))
		return nil
	}
	if err := parsed.Validate(); err != nil {
		c.store(key, nil, now.Add(c.ttl))
		return nil
	}
	parsed.RepoFullName = owner + "/" + repo
	c.store(key, &parsed, now.Add(c.ttl))
	return &parsed
}

// Peek returns a cached repo override if present without making any network requests.
func (c *repoConfigCache) Peek(owner, repo, ref string) *domain.RepoOverride {
	key := strings.ToLower(owner + "/" + repo + "@" + ref)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if ent, ok := c.entries[key]; ok {
		return ent.override
	}
	return nil
}

func (c *repoConfigCache) store(key string, override *domain.RepoOverride, exp time.Time) {
	c.mu.Lock()
	c.entries[key] = cachedRepoConfig{override: override, expiresAt: exp}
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
