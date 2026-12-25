package github

type apiUser struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	SiteAdmin bool   `json:"site_admin"`
}

type apiRepo struct {
	FullName           string `json:"full_name"`
	DefaultBranch      string `json:"default_branch"`
	AllowMergeCommit   bool   `json:"allow_merge_commit"`
	AllowSquashMerge   bool   `json:"allow_squash_merge"`
	AllowRebaseMerge   bool   `json:"allow_rebase_merge"`
	DeleteBranchOnAuto bool   `json:"delete_branch_on_merge"`
	Archived           bool   `json:"archived"`
	Private            bool   `json:"private"`
	Description        string `json:"description"`
	HTMLURL            string `json:"html_url"`
}

type apiBranch struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
	Commit    struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}

type apiBranchProtection struct {
	RequiredStatusChecks *struct {
		Strict   bool     `json:"strict"`
		Contexts []string `json:"contexts"`
		Checks   []struct {
			Context string `json:"context"`
		} `json:"checks"`
	} `json:"required_status_checks"`
	EnforceAdmins *struct {
		Enabled bool `json:"enabled"`
	} `json:"enforce_admins"`
	RequiredPullRequestReviews *struct {
		RequiredApprovingReviewCount int `json:"required_approving_review_count"`
	} `json:"required_pull_request_reviews"`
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
	Mergeable      *bool       `json:"mergeable"`
	Merged         bool        `json:"merged"`
	MergeCommitSHA *string     `json:"merge_commit_sha"`
	HTMLURL        string      `json:"html_url"`
	User           *apiUser    `json:"user"`
	Base           apiPRBranch `json:"base"`
	Head           apiPRBranch `json:"head"`
	Labels         []apiLabel  `json:"labels"`
}

type apiMergeResponse struct {
	SHA     string `json:"sha"`
	Merged  bool   `json:"merged"`
	Message string `json:"message"`
}

type apiPullReview struct {
	ID          int64    `json:"id"`
	User        *apiUser `json:"user"`
	State       string   `json:"state"`
	SubmittedAt string   `json:"submitted_at"`
}

type apiPullFile struct {
	Filename string `json:"filename"`
}

type apiCommitStatus struct {
	Creator     *apiUser `json:"creator"`
	Context     string   `json:"context"`
	State       string   `json:"state"`
	Description string   `json:"description"`
	TargetURL   string   `json:"target_url"`
}

type apiCombinedStatus struct {
	State      string            `json:"state"`
	TotalCount int               `json:"total_count"`
	Statuses   []apiCommitStatus `json:"statuses"`
}

type apiCheckRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HTMLURL    string `json:"html_url"`
	App        *struct {
		ID int64 `json:"id"`
	} `json:"app"`
	Output *struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	} `json:"output"`
}

type apiCheckRunsResponse struct {
	TotalCount int           `json:"total_count"`
	CheckRuns  []apiCheckRun `json:"check_runs"`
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

type apiActionJob struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Conclusion  string   `json:"conclusion"`
	HTMLURL     string   `json:"html_url"`
	Labels      []string `json:"labels"`
	RunnerID    int64    `json:"runner_id"`
	RunnerName  string   `json:"runner_name"`
	CreatedAt   string   `json:"created_at"`
	StartedAt   string   `json:"started_at"`
	CompletedAt string   `json:"completed_at"`
}

type apiActionJobsResponse struct {
	TotalCount int            `json:"total_count"`
	Jobs       []apiActionJob `json:"jobs"`
}

type apiIssueComment struct {
	ID   int64    `json:"id"`
	User *apiUser `json:"user"`
	Body string   `json:"body"`
}

type apiCollaboratorPermission struct {
	Permission string `json:"permission"`
}

type apiFileContent struct {
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

type apiErrorBody struct {
	Message string `json:"message"`
}
