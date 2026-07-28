package jobs

// SearchJobs is a placeholder for the future automated job-search pipeline.
// It will enqueue scrapes/API calls driven by cvs.context.search.queries
// and filter via search.must_have / nice_to_have / exclude_keywords.
type SearchJobsArgs struct {
	UserID string `json:"user_id"`
	CVID   string `json:"cv_id"`
}

func (SearchJobsArgs) Kind() string { return "search_jobs" }
