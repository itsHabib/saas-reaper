// Package review implements pure PR diff parsing, Stage 0 guards, Stage 2 signal judging,
// incremental delta planning, HMAC verification, and review orchestration policy.
package review

import "errors"

// Sentinel policy errors returned by the review domain.
var (
	ErrInvalidDiff   = errors.New("invalid unified diff")
	ErrInvalidInput  = errors.New("invalid review input")
	ErrSuperseded    = errors.New("review superseded by newer head commit")
	ErrMissingGitHub = errors.New("github client not configured for diff fetch")
)

// Request describes an incoming pull request or Studio review request.
type Request struct {
	ScopeKey    string `json:"scopeKey"`
	Repo        string `json:"repo"`
	PRNumber    int    `json:"prNumber"`
	BaseSHA     string `json:"baseSha"`
	HeadSHA     string `json:"headSha"`
	Diff        string `json:"diff"`
	MinSeverity string `json:"minSeverity"`
	Actor       string `json:"actor"`
	Publish     bool   `json:"publish"`
	ForceFull   bool   `json:"forceFull"`
	ResetBefore bool   `json:"resetBefore"`
}

// Report is the complete JSON payload shared by API triggers, storage, and Studio.
type Report struct {
	RunID               int64               `json:"runId"`
	Repo                string              `json:"repo"`
	PRNumber            int                 `json:"prNumber"`
	HeadSHA             string              `json:"headSha"`
	Status              string              `json:"status"`
	Gate                string              `json:"gate"`
	GateReason          string              `json:"gateReason"`
	Walkthrough         []string            `json:"walkthrough"`
	Mermaid             string              `json:"mermaid"`
	Delta               DeltaSummary        `json:"delta"`
	Stages              StagesSummary       `json:"stages"`
	Files               []DiffFile          `json:"files"`
	PublishedFindings   []PublishedFinding  `json:"publishedFindings"`
	FileSummaryNotes    []FileSummaryNote   `json:"fileSummaryNotes"`
	SuppressedFindings  []SuppressedFinding `json:"suppressedFindings"`
	GitHubReviewPayload GitHubReviewPayload `json:"githubReviewPayload"`
	CostReceipt         CostReceipt         `json:"costReceipt"`
}

// DeltaSummary captures incremental hunk skipping and thread auto-resolution metrics.
type DeltaSummary struct {
	TotalHunks            int              `json:"totalHunks"`
	ReviewedHunks         int              `json:"reviewedHunks"`
	SkippedUnchangedHunks int              `json:"skippedUnchangedHunks"`
	ResolvedThreads       []ResolvedThread `json:"resolvedThreads"`
	OpenThreadsCount      int              `json:"openThreadsCount"`
}

// ResolvedThread records a prior review thread closed after a fix commit.
type ResolvedThread struct {
	ThreadID      string `json:"threadId"`
	Path          string `json:"path"`
	Line          int    `json:"line"`
	Title         string `json:"title"`
	ResolvedBySHA string `json:"resolvedBySha"`
}

// StagesSummary aggregates metrics and candidate outputs across all three pipeline stages.
type StagesSummary struct {
	Stage0Guards      Stage0Output  `json:"stage0Guards"`
	Stage1Specialists Stage1Output  `json:"stage1Specialists"`
	Stage2Judge       Stage2Summary `json:"stage2Judge"`
}

// Stage0Output reports deterministic zero-token diff guard results.
type Stage0Output struct {
	DurationMS    int64              `json:"durationMs"`
	TokensUsed    int                `json:"tokensUsed"`
	FindingsCount int                `json:"findingsCount"`
	Findings      []CandidateFinding `json:"findings"`
}

// Stage1Output reports parallel specialist pass execution results.
type Stage1Output struct {
	Mode             string             `json:"mode"`
	Passes           []string           `json:"passes"`
	TokensUsed       int                `json:"tokensUsed"`
	RawFindingsCount int                `json:"rawFindingsCount"`
	Findings         []CandidateFinding `json:"findings"`
}

// Stage2Summary reports Stage 2 Signal Judge filtering and verification counts.
type Stage2Summary struct {
	MinSeverity              string `json:"minSeverity"`
	PublishedCount           int    `json:"publishedCount"`
	CorroboratedCount        int    `json:"corroboratedCount"`
	SuppressedNitpicksCount  int    `json:"suppressedNitpicksCount"`
	OutOfHunkPromotedCount   int    `json:"outOfHunkPromotedCount"`
	VerifiedSuggestionsCount int    `json:"verifiedSuggestionsCount"`
}

// CandidateFinding is an unjudged finding produced by Stage 0 or Stage 1.
type CandidateFinding struct {
	Source         string `json:"source"`
	Severity       string `json:"severity"`
	Category       string `json:"category"`
	RuleKey        string `json:"ruleKey"`
	Title          string `json:"title"`
	Body           string `json:"body"`
	Path           string `json:"path"`
	Side           string `json:"side"`
	StartLine      int    `json:"startLine"`
	Line           int    `json:"line"`
	Suggestion     string `json:"suggestion,omitempty"`
	ReplacedSource string `json:"replacedSource,omitempty"`
}

// PublishedFinding is a verified, deduplicated inline finding anchored inside a diff hunk.
type PublishedFinding struct {
	ID                 string   `json:"id"`
	Severity           string   `json:"severity"`
	Category           string   `json:"category"`
	RuleKey            string   `json:"ruleKey,omitempty"`
	Title              string   `json:"title"`
	Body               string   `json:"body"`
	Path               string   `json:"path"`
	Side               string   `json:"side"`
	StartLine          int      `json:"startLine"`
	Line               int      `json:"line"`
	InHunk             bool     `json:"inHunk"`
	Sources            []string `json:"sources"`
	AgreementCount     int      `json:"agreementCount"`
	Suggestion         string   `json:"suggestion,omitempty"`
	SuggestionVerified bool     `json:"suggestionVerified"`
	ReplacedSource     string   `json:"replacedSource,omitempty"`
}

// FileSummaryNote is an out-of-hunk finding promoted into the PR summary to avoid GitHub 422s.
type FileSummaryNote struct {
	ID             string   `json:"id"`
	Severity       string   `json:"severity"`
	Category       string   `json:"category"`
	RuleKey        string   `json:"ruleKey,omitempty"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Path           string   `json:"path"`
	OriginalLine   int      `json:"originalLine"`
	Sources        []string `json:"sources"`
	AgreementCount int      `json:"agreementCount"`
}

// SuppressedFinding records a candidate stripped by the Stage 2 severity floor with an audit reason.
type SuppressedFinding struct {
	Severity string `json:"severity"`
	Source   string `json:"source"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Title    string `json:"title"`
	Reason   string `json:"reason"`
}

// GitHubReviewPayload matches GitHub REST v3 pulls/{number}/reviews request fields.
type GitHubReviewPayload struct {
	Event    string                `json:"event"`
	Body     string                `json:"body"`
	Comments []GitHubReviewComment `json:"comments"`
}

// GitHubReviewComment is a single wire-safe line-anchored review comment.
type GitHubReviewComment struct {
	Path      string `json:"path"`
	Side      string `json:"side"`
	StartLine int    `json:"start_line,omitempty"`
	Line      int    `json:"line"`
	Body      string `json:"body"`
}

// CostReceipt quantifies token usage, delta savings, and seat-cost comparison.
type CostReceipt struct {
	TokensUsed          int     `json:"tokensUsed"`
	TokensSavedByDelta  int     `json:"tokensSavedByDelta"`
	EstimatedRunCostUSD float64 `json:"estimatedRunCostUsd"`
	SaasSeatMonthlyUSD  int     `json:"saasSeatMonthlyUsd"`
	DefaultTeamSeats    int     `json:"defaultTeamSeats"`
}

// ThreadRecord represents a persistent review thread stored across PR commits.
type ThreadRecord struct {
	ThreadID      string `json:"threadId"`
	ScopeKey      string `json:"scopeKey"`
	Repo          string `json:"repo"`
	PRNumber      int    `json:"prNumber"`
	Path          string `json:"path"`
	Line          int    `json:"line"`
	Side          string `json:"side"`
	RuleKey       string `json:"ruleKey"`
	Title         string `json:"title"`
	Severity      string `json:"severity"`
	Category      string `json:"category"`
	Status        string `json:"status"`
	OpenedBySHA   string `json:"openedBySha"`
	ResolvedBySHA string `json:"resolvedBySha,omitempty"`
	CreatedAt     string `json:"createdAt"`
	ResolvedAt    string `json:"resolvedAt,omitempty"`
}

// PRState holds prior hunk digests and open threads for incremental review planning.
type PRState struct {
	PriorDigests map[string]bool
	OpenThreads  []ThreadRecord
}

// PullRequestMeta holds GitHub pull request metadata returned by the REST API.
type PullRequestMeta struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	BaseSHA string `json:"baseSha"`
	HeadSHA string `json:"headSha"`
}

// AuditEvent is an append-only lifecycle evidence row exposed by GET /v1/audit.
type AuditEvent struct {
	Sequence  int64  `json:"sequence"`
	Kind      string `json:"kind"`
	Actor     string `json:"actor"`
	Repo      string `json:"repo"`
	PRNumber  int    `json:"prNumber"`
	HeadSHA   string `json:"headSha"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"createdAt"`
}
