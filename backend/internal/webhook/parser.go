package webhook

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/GeWuYou/mergerail/internal/forge"
)

// RequestMeta holds provider-specific routing and verification metadata extracted from HTTP headers.
type RequestMeta struct {
	Provider   string
	Event      string
	EventType  string
	DeliveryID string
}

// ParsedWebhook is the provider-neutral normalized representation of an inbound forge webhook payload.
type ParsedWebhook struct {
	Provider            string
	Event               string
	EventType           string
	Action              string
	Owner               string
	Repo                string
	RepoName            string
	Sender              string
	CommentAuthor       string
	BurstSHA            string
	PRComment           *PRCommentEvent
	NonCreatedPRComment bool
	IsBotAction         bool
}

// Parser normalizes inbound webhooks from supported forge providers.
type Parser interface {
	Detect(headers http.Header) RequestMeta
	Verify(meta RequestMeta, secret string, headers http.Header, body []byte) bool
	Parse(provider, event, eventType string, body []byte) (ParsedWebhook, error)
}

// MultiForgeParser detects, verifies, and parses Gitea, Forgejo, GitHub, and GitLab webhooks.
type MultiForgeParser struct{}

// Detect inspects inbound HTTP headers to identify the forge provider, event, and delivery ID.
func (MultiForgeParser) Detect(headers http.Header) RequestMeta {
	if ev := strings.TrimSpace(headers.Get("X-Forgejo-Event")); ev != "" {
		return RequestMeta{
			Provider:   forge.TypeForgejo,
			Event:      strings.ToLower(ev),
			EventType:  strings.ToLower(strings.TrimSpace(headers.Get("X-Forgejo-Event-Type"))),
			DeliveryID: firstHeaderValue(headers, "X-Forgejo-Delivery", "X-Gitea-Delivery"),
		}
	}
	if ev := strings.TrimSpace(headers.Get("X-Gitea-Event")); ev != "" {
		return RequestMeta{
			Provider:   forge.TypeGitea,
			Event:      strings.ToLower(ev),
			EventType:  strings.ToLower(strings.TrimSpace(headers.Get("X-Gitea-Event-Type"))),
			DeliveryID: firstHeaderValue(headers, "X-Gitea-Delivery", "X-Forgejo-Delivery"),
		}
	}
	if ev := strings.TrimSpace(headers.Get("X-GitHub-Event")); ev != "" {
		return RequestMeta{
			Provider:   forge.TypeGitHub,
			Event:      strings.ToLower(ev),
			DeliveryID: firstHeaderValue(headers, "X-GitHub-Delivery"),
		}
	}
	if ev := strings.TrimSpace(headers.Get("X-Gitlab-Event")); ev != "" ||
		strings.TrimSpace(headers.Get("X-Gitlab-Token")) != "" ||
		strings.TrimSpace(headers.Get("X-Gitlab-Event-UUID")) != "" {
		return RequestMeta{
			Provider:   forge.TypeGitLab,
			Event:      normalizeGitLabEvent(ev),
			DeliveryID: firstHeaderValue(headers, "X-Gitlab-Event-UUID"),
		}
	}
	return RequestMeta{
		Provider:   forge.TypeGitea,
		DeliveryID: firstHeaderValue(headers, "X-Forgejo-Delivery", "X-Gitea-Delivery", "X-GitHub-Delivery", "X-Gitlab-Event-UUID"),
	}
}

// Verify checks the inbound webhook HMAC signature or shared token for the detected provider.
func (MultiForgeParser) Verify(meta RequestMeta, secret string, headers http.Header, body []byte) bool {
	switch meta.Provider {
	case forge.TypeGitLab:
		return VerifyGitLabToken(secret, headers.Get("X-Gitlab-Token"))
	case forge.TypeGitHub:
		return VerifySignature(secret, body, headers.Get("X-Hub-Signature-256"))
	default:
		sig := firstHeaderValue(headers, "X-Forgejo-Signature", "X-Gitea-Signature", "X-Hub-Signature-256")
		return VerifySignature(secret, body, sig)
	}
}

type standardWebhookPayload struct {
	Action      string `json:"action"`
	SHA         string `json:"sha"`
	IsPull      bool   `json:"is_pull"`
	WorkflowRun *struct {
		HeadSHA string `json:"head_sha"`
	} `json:"workflow_run"`
	CheckRun *struct {
		HeadSHA string `json:"head_sha"`
	} `json:"check_run"`
	CheckSuite *struct {
		HeadSHA string `json:"head_sha"`
	} `json:"check_suite"`
	Repository *struct {
		FullName string `json:"full_name"`
		Name     string `json:"name"`
		Owner    *struct {
			Login    string `json:"login"`
			Username string `json:"username"`
		} `json:"owner"`
	} `json:"repository"`
	Sender *struct {
		Login    string `json:"login"`
		Username string `json:"username"`
	} `json:"sender"`
	Issue *struct {
		Number      int             `json:"number"`
		PullRequest json.RawMessage `json:"pull_request"`
	} `json:"issue"`
	Comment *struct {
		ID   int64  `json:"id"`
		Body string `json:"body"`
		User *struct {
			Login    string `json:"login"`
			Username string `json:"username"`
		} `json:"user"`
	} `json:"comment"`
}

type gitlabWebhookPayload struct {
	ObjectKind  string `json:"object_kind"`
	EventType   string `json:"event_type"`
	SHA         string `json:"sha"`
	CheckoutSHA string `json:"checkout_sha"`
	Project     *struct {
		PathWithNamespace string `json:"path_with_namespace"`
		Namespace         string `json:"namespace"`
		Name              string `json:"name"`
	} `json:"project"`
	User *struct {
		Username string `json:"username"`
		Name     string `json:"name"`
	} `json:"user"`
	Commit *struct {
		ID  string `json:"id"`
		SHA string `json:"sha"`
	} `json:"commit"`
	MergeRequest *struct {
		IID int `json:"iid"`
	} `json:"merge_request"`
	ObjectAttributes *struct {
		ID           int64  `json:"id"`
		IID          int    `json:"iid"`
		Action       string `json:"action"`
		Status       string `json:"status"`
		SHA          string `json:"sha"`
		Note         string `json:"note"`
		NoteableType string `json:"noteable_type"` //nolint:misspell // GitLab webhook API field name
	} `json:"object_attributes"`
}

// Parse decodes raw JSON into a provider-neutral ParsedWebhook.
func (MultiForgeParser) Parse(provider, event, eventType string, body []byte) (ParsedWebhook, error) {
	if provider == forge.TypeGitLab || (provider == "" && looksLikeGitLabPayload(event, body)) {
		return parseGitLabPayload(event, eventType, body)
	}
	return parseStandardPayload(provider, event, eventType, body)
}

func looksLikeGitLabPayload(event string, body []byte) bool {
	switch strings.ToLower(strings.TrimSpace(event)) {
	case "merge_request", "note", "pipeline", "merge request hook", "note hook", "pipeline hook", "push hook":
		return true
	}
	var probe struct {
		ObjectKind string `json:"object_kind"`
		Project    *struct {
			PathWithNamespace string `json:"path_with_namespace"`
		} `json:"project"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return false
	}
	return strings.TrimSpace(probe.ObjectKind) != "" ||
		(probe.Project != nil && strings.TrimSpace(probe.Project.PathWithNamespace) != "")
}

func parseStandardPayload(provider, event, eventType string, body []byte) (ParsedWebhook, error) {
	var payload standardWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return ParsedWebhook{}, err
	}
	owner, repo, repoName := extractStandardRepo(payload)
	sender := ""
	if payload.Sender != nil {
		sender = firstNonEmptyStr(payload.Sender.Login, payload.Sender.Username)
	}
	commentAuthor := ""
	if payload.Comment != nil && payload.Comment.User != nil {
		commentAuthor = firstNonEmptyStr(payload.Comment.User.Login, payload.Comment.User.Username)
	}
	parsed := ParsedWebhook{
		Provider:      provider,
		Event:         event,
		EventType:     eventType,
		Action:        payload.Action,
		Owner:         owner,
		Repo:          repo,
		RepoName:      repoName,
		Sender:        sender,
		CommentAuthor: commentAuthor,
		BurstSHA:      extractStandardBurstSHA(payload),
		IsBotAction:   isStandardBotAction(event, eventType, payload.Action),
	}
	if prComment, ok := extractStandardPRComment(event, eventType, owner, repo, payload); ok {
		parsed.PRComment = &prComment
	} else if isStandardNonCreatedPRComment(event, eventType, payload) {
		parsed.NonCreatedPRComment = true
	}
	return parsed, nil
}

func parseGitLabPayload(event, eventType string, body []byte) (ParsedWebhook, error) {
	var payload gitlabWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return ParsedWebhook{}, err
	}
	normEvent := normalizeGitLabEvent(firstNonEmptyStr(payload.ObjectKind, event))
	owner, repo, repoName := extractGitLabRepo(payload)
	action := ""
	if payload.ObjectAttributes != nil {
		action = firstNonEmptyStr(payload.ObjectAttributes.Action, payload.ObjectAttributes.Status)
	}
	sender := ""
	if payload.User != nil {
		sender = firstNonEmptyStr(payload.User.Username, payload.User.Name)
	}
	parsed := ParsedWebhook{
		Provider:    forge.TypeGitLab,
		Event:       normEvent,
		EventType:   eventType,
		Action:      action,
		Owner:       owner,
		Repo:        repo,
		RepoName:    repoName,
		Sender:      sender,
		BurstSHA:    extractGitLabBurstSHA(payload),
		IsBotAction: normEvent == "note",
	}
	if normEvent == "note" && payload.ObjectAttributes != nil &&
		strings.EqualFold(strings.TrimSpace(payload.ObjectAttributes.NoteableType), "MergeRequest") &&
		payload.MergeRequest != nil && payload.MergeRequest.IID > 0 {
		noteAction := strings.ToLower(strings.TrimSpace(payload.ObjectAttributes.Action))
		if noteAction == "" || noteAction == "create" {
			parsed.CommentAuthor = sender
			parsed.PRComment = &PRCommentEvent{
				Owner:     owner,
				Repo:      repo,
				PRNumber:  payload.MergeRequest.IID,
				CommentID: payload.ObjectAttributes.ID,
				Author:    sender,
				Body:      payload.ObjectAttributes.Note,
			}
		} else {
			parsed.NonCreatedPRComment = true
		}
	}
	return parsed, nil
}

func normalizeGitLabEvent(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "merge request hook", "merge_request":
		return "merge_request"
	case "note hook", "note":
		return "note"
	case "pipeline hook", "pipeline":
		return "pipeline"
	case "push hook", "push":
		return "push"
	case "job hook", "build":
		return "build"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func extractGitLabRepo(payload gitlabWebhookPayload) (string, string, string) {
	if payload.Project == nil {
		return "", "", ""
	}
	full := strings.Trim(strings.TrimSpace(payload.Project.PathWithNamespace), "/")
	if idx := strings.LastIndex(full, "/"); idx > 0 && idx < len(full)-1 {
		owner, repo := full[:idx], full[idx+1:]
		return owner, repo, owner + "/" + repo
	}
	owner := strings.TrimSpace(payload.Project.Namespace)
	repo := strings.TrimSpace(payload.Project.Name)
	if owner == "" || repo == "" {
		return owner, repo, ""
	}
	return owner, repo, owner + "/" + repo
}

func extractGitLabBurstSHA(payload gitlabWebhookPayload) string {
	if payload.ObjectAttributes != nil && strings.TrimSpace(payload.ObjectAttributes.SHA) != "" {
		return strings.TrimSpace(payload.ObjectAttributes.SHA)
	}
	if payload.Commit != nil {
		if sha := firstNonEmptyStr(payload.Commit.ID, payload.Commit.SHA); sha != "" {
			return sha
		}
	}
	return firstNonEmptyStr(payload.CheckoutSHA, payload.SHA)
}

func extractStandardRepo(payload standardWebhookPayload) (string, string, string) {
	if payload.Repository == nil {
		return "", "", ""
	}
	owner, repo := extractOwnerRepo(payload.Repository.FullName, payload.Repository.Name, payload.Repository.Owner)
	if owner == "" || repo == "" {
		return owner, repo, ""
	}
	return owner, repo, owner + "/" + repo
}

func extractStandardBurstSHA(payload standardWebhookPayload) string {
	if sha := strings.TrimSpace(payload.SHA); sha != "" {
		return sha
	}
	if payload.WorkflowRun != nil && strings.TrimSpace(payload.WorkflowRun.HeadSHA) != "" {
		return strings.TrimSpace(payload.WorkflowRun.HeadSHA)
	}
	if payload.CheckRun != nil && strings.TrimSpace(payload.CheckRun.HeadSHA) != "" {
		return strings.TrimSpace(payload.CheckRun.HeadSHA)
	}
	if payload.CheckSuite != nil && strings.TrimSpace(payload.CheckSuite.HeadSHA) != "" {
		return strings.TrimSpace(payload.CheckSuite.HeadSHA)
	}
	return ""
}

func extractStandardPRComment(event, eventType, owner, repo string, payload standardWebhookPayload) (PRCommentEvent, bool) {
	isCommentEvent := event == "issue_comment" || event == "pull_request_comment" || eventType == "pull_request_comment"
	if !isCommentEvent || !strings.EqualFold(strings.TrimSpace(payload.Action), "created") {
		return PRCommentEvent{}, false
	}
	if payload.Issue == nil || payload.Issue.Number <= 0 || payload.Comment == nil {
		return PRCommentEvent{}, false
	}
	if !payload.IsPull && !isNonNullJSON(payload.Issue.PullRequest) {
		return PRCommentEvent{}, false
	}
	author := ""
	if payload.Comment.User != nil {
		author = firstNonEmptyStr(payload.Comment.User.Login, payload.Comment.User.Username)
	}
	if author == "" && payload.Sender != nil {
		author = firstNonEmptyStr(payload.Sender.Login, payload.Sender.Username)
	}
	return PRCommentEvent{
		Owner:     owner,
		Repo:      repo,
		PRNumber:  payload.Issue.Number,
		CommentID: payload.Comment.ID,
		Author:    author,
		Body:      payload.Comment.Body,
	}, true
}

func isStandardNonCreatedPRComment(event, eventType string, payload standardWebhookPayload) bool {
	isCommentEvent := event == "issue_comment" || event == "pull_request_comment" || eventType == "pull_request_comment"
	if !isCommentEvent || strings.EqualFold(strings.TrimSpace(payload.Action), "created") {
		return false
	}
	return payload.IsPull || (payload.Issue != nil && isNonNullJSON(payload.Issue.PullRequest))
}

func isStandardBotAction(event, eventType, action string) bool {
	return event == "issue_comment" ||
		event == "pull_request_comment" ||
		eventType == "pull_request_comment" ||
		eventType == "pull_request_label" ||
		action == "label_updated" ||
		action == "label_cleared" ||
		action == "labeled" ||
		action == "unlabeled"
}

func firstHeaderValue(h http.Header, names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(h.Get(name)); v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
