package gitlab

type apiUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
}

type apiProject struct {
	PathWithNamespace         string `json:"path_with_namespace"`
	DefaultBranch             string `json:"default_branch"`
	MergeMethod               string `json:"merge_method"`
	RemoveSourceBranchOnMerge bool   `json:"remove_source_branch_after_merge"`
	SquashOption              string `json:"squash_option"`
	JobsEnabled               bool   `json:"jobs_enabled"`
	BuildsAccessLevel         string `json:"builds_access_level"`
	Archived                  bool   `json:"archived"`
	Visibility                string `json:"visibility"`
	Mirror                    bool   `json:"mirror"`
	Description               string `json:"description"`
	WebURL                    string `json:"web_url"`
}

type apiBranch struct {
	Name   string `json:"name"`
	Commit struct {
		ID string `json:"id"`
	} `json:"commit"`
}

type apiProtectedBranch struct {
	Name           string `json:"name"`
	AllowForcePush bool   `json:"allow_force_push"`
}

type apiApprovalRule struct {
	ApprovalsRequired int `json:"approvals_required"`
}

type apiLabel struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type apiMergeRequest struct {
	IID                 int      `json:"iid"`
	State               string   `json:"state"`
	Title               string   `json:"title"`
	Description         string   `json:"description"`
	Draft               bool     `json:"draft"`
	WorkInProgress      bool     `json:"work_in_progress"`
	MergeStatus         string   `json:"merge_status"`
	DetailedMergeStatus string   `json:"detailed_merge_status"`
	HasConflicts        bool     `json:"has_conflicts"`
	MergeCommitSHA      string   `json:"merge_commit_sha"`
	SquashCommitSHA     string   `json:"squash_commit_sha"`
	SHA                 string   `json:"sha"`
	SourceBranch        string   `json:"source_branch"`
	TargetBranch        string   `json:"target_branch"`
	SourceProjectID     int64    `json:"source_project_id"`
	TargetProjectID     int64    `json:"target_project_id"`
	WebURL              string   `json:"web_url"`
	Labels              []string `json:"labels"`
	Author              *apiUser `json:"author"`
	DiffRefs            *struct {
		BaseSHA string `json:"base_sha"`
		HeadSHA string `json:"head_sha"`
	} `json:"diff_refs"`
}

type apiMRChanges struct {
	Changes []struct {
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
	} `json:"changes"`
}

type apiMRApprovals struct {
	ApprovedBy []struct {
		User *apiUser `json:"user"`
	} `json:"approved_by"`
}

type apiMRNote struct {
	ID        int64    `json:"id"`
	Body      string   `json:"body"`
	System    bool     `json:"system"`
	Author    *apiUser `json:"author"`
	CreatedAt string   `json:"created_at"`
}

type apiMember struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	AccessLevel int    `json:"access_level"`
}

type apiCommitStatus struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Description string   `json:"description"`
	TargetURL   string   `json:"target_url"`
	Author      *apiUser `json:"author"`
}

type apiPipeline struct {
	ID     int64  `json:"id"`
	IID    int64  `json:"iid"`
	Ref    string `json:"ref"`
	SHA    string `json:"sha"`
	Status string `json:"status"`
	Source string `json:"source"`
	WebURL string `json:"web_url"`
}

type apiPipelineJob struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Stage      string   `json:"stage"`
	Status     string   `json:"status"`
	WebURL     string   `json:"web_url"`
	TagList    []string `json:"tag_list"`
	CreatedAt  string   `json:"created_at"`
	StartedAt  string   `json:"started_at"`
	FinishedAt string   `json:"finished_at"`
	Runner     *struct {
		ID          int64  `json:"id"`
		Description string `json:"description"`
		Name        string `json:"name"`
	} `json:"runner"`
}

type apiFileContent struct {
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

type apiErrorBody struct {
	Message any    `json:"message"`
	Error   string `json:"error"`
}
