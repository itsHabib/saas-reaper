// Package githubwire implements the GitHub REST v3 client and a wire-strict local Mock GitHub
// server that rejects any out-of-hunk or cross-hunk review comment with 422 Unprocessable Entity.
package githubwire

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

// Client calls GitHub REST v3 pull request and review endpoints.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

type pullRequestResponse struct {
	Number int         `json:"number"`
	Title  string      `json:"title"`
	Base   gitRefField `json:"base"`
	Head   gitRefField `json:"head"`
}

type gitRefField struct {
	SHA string `json:"sha"`
}

type submitReviewRequest struct {
	CommitID string                       `json:"commit_id,omitempty"`
	Event    string                       `json:"event"`
	Body     string                       `json:"body"`
	Comments []review.GitHubReviewComment `json:"comments"`
}

type issueCommentRequest struct {
	Body string `json:"body"`
}

// NewClient constructs a GitHub REST v3 client bound to baseURL.
func NewClient(baseURL, token string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:      strings.TrimSpace(token),
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

// FetchPullRequest retrieves PR metadata including base and head commit SHAs.
func (c *Client) FetchPullRequest(ctx context.Context, repo string, prNumber int) (review.PullRequestMeta, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/pulls/%d", c.baseURL, repo, prNumber)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return review.PullRequestMeta{}, fmt.Errorf("build pull request request: %w", err)
	}
	c.applyHeaders(req, "application/vnd.github+json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return review.PullRequestMeta{}, fmt.Errorf("fetch pull request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return review.PullRequestMeta{}, fmt.Errorf("read pull request body: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return review.PullRequestMeta{}, fmt.Errorf("github fetch pull request status %d: %s", resp.StatusCode, string(raw))
	}
	var parsed pullRequestResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return review.PullRequestMeta{}, fmt.Errorf("decode pull request metadata: %w", err)
	}
	return review.PullRequestMeta{
		Number:  parsed.Number,
		Title:   parsed.Title,
		BaseSHA: parsed.Base.SHA,
		HeadSHA: parsed.Head.SHA,
	}, nil
}

// FetchDiff retrieves the raw unified diff for a pull request.
func (c *Client) FetchDiff(ctx context.Context, repo string, prNumber int) (string, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/pulls/%d", c.baseURL, repo, prNumber)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("build diff request: %w", err)
	}
	c.applyHeaders(req, "application/vnd.github.v3.diff")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch diff: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", fmt.Errorf("read diff body: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("github fetch diff status %d: %s", resp.StatusCode, string(raw))
	}
	return string(raw), nil
}

// SubmitReview posts a consolidated pull request review with inline line-anchored comments.
func (c *Client) SubmitReview(ctx context.Context, repo string, prNumber int, headSHA string, payload review.GitHubReviewPayload) error {
	endpoint := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", c.baseURL, repo, prNumber)
	bodyBytes, err := json.Marshal(submitReviewRequest{
		CommitID: headSHA,
		Event:    payload.Event,
		Body:     payload.Body,
		Comments: payload.Comments,
	})
	if err != nil {
		return fmt.Errorf("marshal github review payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("build submit review request: %w", err)
	}
	c.applyHeaders(req, "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("submit github review: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("read submit review response: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("github submit review status %d: %s", resp.StatusCode, string(raw))
	}
	return nil
}

// PostIssueComment posts a PR conversation comment summarizing resolved threads.
func (c *Client) PostIssueComment(ctx context.Context, repo string, prNumber int, body string) error {
	endpoint := fmt.Sprintf("%s/repos/%s/issues/%d/comments", c.baseURL, repo, prNumber)
	bodyBytes, err := json.Marshal(issueCommentRequest{Body: body})
	if err != nil {
		return fmt.Errorf("marshal issue comment: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("build issue comment request: %w", err)
	}
	c.applyHeaders(req, "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("post issue comment: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read issue comment response: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("github post comment status %d: %s", resp.StatusCode, string(raw))
	}
	return nil
}

func (c *Client) applyHeaders(req *http.Request, accept string) {
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}
