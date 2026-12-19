package gitea

type apiUser struct {
	ID      int64  `json:"id"`
	Login   string `json:"login"`
	IsAdmin bool   `json:"is_admin"`
}

type apiRepo struct {
	FullName                  string `json:"full_name"`
	DefaultBranch             string `json:"default_branch"`
	DefaultMergeStyle         string `json:"default_merge_style"`
	DefaultDeleteBranch       bool   `json:"default_delete_branch_after_merge"`
	AllowMergeCommits         bool   `json:"allow_merge_commits"`
	AllowSquashMerge          bool   `json:"allow_squash_merge"`
	AllowFastForwardOnlyMerge bool   `json:"allow_fast_forward_only_merge"`
	AllowManualMerge          bool   `json:"allow_manual_merge"`
	AutodetectManualMerge     bool   `json:"autodetect_manual_merge"`
	HasActions                bool   `json:"has_actions"`
	Archived                  bool   `json:"archived"`
	Private                   bool   `json:"private"`
	Mirror                    bool   `json:"mirror"`
	Description               string `json:"description"`
	HTMLURL                   string `json:"html_url"`
}

type apiBranch struct {
	Name   string `json:"name"`
	Commit struct {
		ID string `json:"id"`
	} `json:"commit"`
}

type apiLabel struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type apiPRRepo struct {
	FullName string `json:"full_name"`
}

type apiPRBranch struct {
	Ref  string     `json:"ref"`
	SHA  string     `json:"sha"`
	Repo *apiPRRepo `json:"repo,omitempty"`
}

type apiPullRequest struct {
	Number         int         `json:"number"`
	State          string      `json:"state"`
	Title          string      `json:"title"`
	Body           string      `json:"body"`
	Draft          bool        `json:"draft"`
	Mergeable      bool        `json:"mergeable"`
	Merged         bool        `json:"merged"`
	MergeBase      string      `json:"merge_base"`
	MergeCommitSHA *string     `json:"merge_commit_sha"`
	HTMLURL        string      `json:"html_url"`
	User           *apiUser    `json:"user"`
	Base           apiPRBranch `json:"base"`
	Head           apiPRBranch `json:"head"`
	Labels         []apiLabel  `json:"labels"`
}

type apiBranchProtection struct {
	RuleName                string   `json:"rule_name"`
	BranchName              string   `json:"branch_name"`
	EnableStatusCheck       bool     `json:"enable_status_check"`
	StatusCheckContexts     []string `json:"status_check_contexts"`
	BlockOnOutdatedBranch   bool     `json:"block_on_outdated_branch"`
	BlockAdminMergeOverride bool     `json:"block_admin_merge_override"`
	RequiredApprovals       int      `json:"required_approvals"`
}

type apiCommitStatus struct {
	Creator     apiUser `json:"creator"`
	Context     string  `json:"context"`
	Status      string  `json:"status"`
	Description string  `json:"description"`
	TargetURL   string  `json:"target_url"`
}

type apiCombinedStatus struct {
	State      string            `json:"state"`
	TotalCount int               `json:"total_count"`
	Statuses   []apiCommitStatus `json:"statuses"`
}

type apiActionRun struct {
	PullRequests []struct {
		Number int `json:"number"`
	} `json:"pull_requests"`
	ID         int64  `json:"id"`
	RunNumber  int64  `json:"run_number"`
	Path       string `json:"path"`
	Event      string `json:"event"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
	HTMLURL    string `json:"html_url"`
}

type apiActionRunsResponse struct {
	TotalCount   int            `json:"total_count"`
	WorkflowRuns []apiActionRun `json:"workflow_runs"`
}

type apiFileContent struct {
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

type apiErrorBody struct {
	Message string `json:"message"`
}
