package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DockerClient talks directly to the local Docker Engine over Unix domain socket
// using automatic API version negotiation (compatible with Docker 24–29+).
type DockerClient struct {
	httpClient *http.Client
	baseURL    string

	mu         sync.Mutex
	apiVersion string
}

// NewDockerClient constructs a Unix-socket Docker Engine HTTP client.
func NewDockerClient(socketPath string) *DockerClient {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = "/var/run/docker.sock"
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}
	return &DockerClient{
		httpClient: &http.Client{Transport: transport},
		baseURL:    "http://docker",
	}
}

// NewDockerClientWithHTTP constructs a DockerClient backed by a custom base URL and HTTP client (for tests).
func NewDockerClientWithHTTP(baseURL string, client *http.Client) *DockerClient {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &DockerClient{
		httpClient: client,
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

// NegotiateVersion queries GET /version and pins the reported Docker Engine API version.
func (c *DockerClient) NegotiateVersion(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.apiVersion != "" {
		v := c.apiVersion
		c.mu.Unlock()
		return v, nil
	}
	c.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("docker /version: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", fmt.Errorf("docker /version HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		APIVersion string `json:"ApiVersion"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload); err != nil {
		return "", fmt.Errorf("decode docker /version: %w", err)
	}
	v := strings.TrimPrefix(strings.TrimSpace(payload.APIVersion), "v")
	if v == "" {
		return "", errors.New("docker /version returned empty ApiVersion")
	}
	c.mu.Lock()
	c.apiVersion = v
	c.mu.Unlock()
	return v, nil
}

func (c *DockerClient) endpoint(ctx context.Context, path string) (string, error) {
	v, err := c.NegotiateVersion(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/v%s%s", c.baseURL, v, path), nil
}

// PullImage pulls a container image (by digest or tag) and inspects the JSON progress stream for errors.
func (c *DockerClient) PullImage(ctx context.Context, imageRef string) error {
	u, err := c.endpoint(ctx, "/images/create?fromImage="+url.QueryEscape(imageRef))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("docker pull %s: %w", imageRef, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("docker pull HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 2<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var evt struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal([]byte(line), &evt) == nil {
			if evt.Error != "" {
				return fmt.Errorf("docker pull error: %s", evt.Error)
			}
			if evt.ErrorDetail.Message != "" {
				return fmt.Errorf("docker pull error: %s", evt.ErrorDetail.Message)
			}
		}
	}
	return scanner.Err()
}

// TagImage applies an additional human-readable repo:tag reference to an existing image.
func (c *DockerClient) TagImage(ctx context.Context, sourceRef, repo, tag string) error {
	q := url.Values{}
	q.Set("repo", repo)
	q.Set("tag", tag)
	u, err := c.endpoint(ctx, "/images/"+url.PathEscape(sourceRef)+"/tag?"+q.Encode())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("docker tag HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// ContainerInspect captures the subset of Docker inspect needed to faithfully recreate a container.
type ContainerInspect struct {
	ID              string         `json:"Id"`
	Name            string         `json:"Name"`
	Image           string         `json:"Image"`
	Config          map[string]any `json:"Config"`
	HostConfig      map[string]any `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]EndpointConfig `json:"Networks"`
	} `json:"NetworkSettings"`
}

// ContainerSummary captures the subset of GET /containers/json fields needed for orphan rollback cleanup.
type ContainerSummary struct {
	ID      string   `json:"Id"`
	Names   []string `json:"Names"`
	State   string   `json:"State"`
	ImageID string   `json:"ImageID"`
}

// ImageSummary captures the subset of GET /images/json fields needed for scoped image cleanup.
type ImageSummary struct {
	ID          string            `json:"Id"`
	RepoTags    []string          `json:"RepoTags"`
	RepoDigests []string          `json:"RepoDigests"`
	Labels      map[string]string `json:"Labels"`
}

// EndpointConfig preserves network aliases and optional IPAM settings on recreate.
type EndpointConfig struct {
	Aliases    []string       `json:"Aliases,omitempty"`
	IPAMConfig map[string]any `json:"IPAMConfig,omitempty"`
}

// InspectContainer retrieves container configuration by name or ID.
func (c *DockerClient) InspectContainer(ctx context.Context, name string) (ContainerInspect, error) {
	u, err := c.endpoint(ctx, "/containers/"+url.PathEscape(name)+"/json")
	if err != nil {
		return ContainerInspect{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return ContainerInspect{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ContainerInspect{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return ContainerInspect{}, fmt.Errorf("docker inspect %s HTTP %d: %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out ContainerInspect
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return ContainerInspect{}, fmt.Errorf("decode docker inspect: %w", err)
	}
	return out, nil
}

// StopContainer sends SIGTERM and waits up to timeoutSec seconds.
func (c *DockerClient) StopContainer(ctx context.Context, name string, timeoutSec int) error {
	u, err := c.endpoint(ctx, fmt.Sprintf("/containers/%s/stop?t=%d", url.PathEscape(name), timeoutSec))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("docker stop %s HTTP %d: %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
}

// RenameContainer renames a container.
func (c *DockerClient) RenameContainer(ctx context.Context, name, newName string) error {
	u, err := c.endpoint(ctx, fmt.Sprintf("/containers/%s/rename?name=%s", url.PathEscape(name), url.QueryEscape(newName)))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("docker rename %s->%s HTTP %d: %s", name, newName, resp.StatusCode, strings.TrimSpace(string(body)))
}

// CreateContainer creates a container with the supplied Docker Engine create payload.
func (c *DockerClient) CreateContainer(ctx context.Context, name string, payload map[string]any) (string, error) {
	u, err := c.endpoint(ctx, "/containers/create?name="+url.QueryEscape(name))
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("docker create %s HTTP %d: %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// ConnectNetwork attaches a container to an additional Docker network.
func (c *DockerClient) ConnectNetwork(ctx context.Context, networkName, containerID string, ep EndpointConfig) error {
	u, err := c.endpoint(ctx, "/networks/"+url.PathEscape(networkName)+"/connect")
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]any{
		"Container":      containerID,
		"EndpointConfig": ep,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("docker network connect %s HTTP %d: %s", networkName, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// StartContainer starts a created or stopped container.
func (c *DockerClient) StartContainer(ctx context.Context, name string) error {
	u, err := c.endpoint(ctx, "/containers/"+url.PathEscape(name)+"/start")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("docker start %s HTTP %d: %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
}

// RemoveContainer removes a container.
func (c *DockerClient) RemoveContainer(ctx context.Context, name string, force bool) error {
	q := ""
	if force {
		q = "?force=true"
	}
	u, err := c.endpoint(ctx, "/containers/"+url.PathEscape(name)+q)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("docker remove %s HTTP %d: %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
}

// ListContainers returns containers reported by Docker Engine (including stopped containers when all is true).
func (c *DockerClient) ListContainers(ctx context.Context, all bool) ([]ContainerSummary, error) {
	allParam := "false"
	if all {
		allParam = "true"
	}
	u, err := c.endpoint(ctx, "/containers/json?all="+allParam)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("docker list containers HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out []ContainerSummary
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode docker containers: %w", err)
	}
	return out, nil
}

// ListImages returns local images reported by Docker Engine.
func (c *DockerClient) ListImages(ctx context.Context) ([]ImageSummary, error) {
	u, err := c.endpoint(ctx, "/images/json")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("docker list images HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out []ImageSummary
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode docker images: %w", err)
	}
	return out, nil
}

// RemoveImage deletes or untags an image without forcing removal of in-use images.
// Returns (true, false, nil) on 200/204, (false, false, nil) on 404, and (false, true, nil) on 409 conflict.
func (c *DockerClient) RemoveImage(ctx context.Context, refOrID string) (removed bool, conflict bool, err error) {
	u, err := c.endpoint(ctx, "/images/"+url.PathEscape(refOrID)+"?force=false&noprune=false")
	if err != nil {
		return false, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return false, false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return true, false, nil
	case http.StatusNotFound:
		return false, false, nil
	case http.StatusConflict:
		return false, true, nil
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return false, false, fmt.Errorf("docker remove image %s HTTP %d: %s", refOrID, resp.StatusCode, strings.TrimSpace(string(body)))
	}
}
