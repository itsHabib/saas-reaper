package passes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

type chatCompletionRequest struct {
	Model       string        `json:"model"`
	Temperature float64       `json:"temperature"`
	Messages    []chatMessage `json:"messages"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionResponse struct {
	Choices []chatChoice `json:"choices"`
	Usage   chatUsage    `json:"usage"`
}

type chatChoice struct {
	Message chatMessage `json:"message"`
}

type chatUsage struct {
	TotalTokens int `json:"total_tokens"`
}

type llmFindingsEnvelope struct {
	Findings []review.CandidateFinding `json:"findings"`
}

func (r *Runner) runBYOModel(ctx context.Context, files []review.DiffFile) (review.Stage1Output, error) {
	diffPrompt := formatFilesForPrompt(files)
	var (
		wg       sync.WaitGroup
		logicOut []review.CandidateFinding
		secOut   []review.CandidateFinding
		logicTok int
		secTok   int
		logicErr error
		secErr   error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		logicOut, logicTok, logicErr = r.invokePass(ctx, "logic-concurrency", "Identify logic, concurrency, and lifecycle bugs plus style nitpicks.", diffPrompt)
	}()
	go func() {
		defer wg.Done()
		secOut, secTok, secErr = r.invokePass(ctx, "security-boundaries", "Identify security, injection, tenant-isolation, and secret leaks.", diffPrompt)
	}()
	wg.Wait()

	if logicErr != nil {
		return review.Stage1Output{}, logicErr
	}
	if secErr != nil {
		return review.Stage1Output{}, secErr
	}

	combined := make([]review.CandidateFinding, 0, len(logicOut)+len(secOut))
	combined = append(combined, logicOut...)
	combined = append(combined, secOut...)
	return review.Stage1Output{
		Mode:             "byo-llm",
		Passes:           []string{"logic-concurrency", "security-boundaries"},
		TokensUsed:       logicTok + secTok,
		RawFindingsCount: len(combined),
		Findings:         combined,
	}, nil
}

func (r *Runner) invokePass(ctx context.Context, passName, directive, diffPrompt string) ([]review.CandidateFinding, int, error) {
	reqBody := chatCompletionRequest{
		Model:       r.model,
		Temperature: 0,
		Messages: []chatMessage{
			{
				Role:    "system",
				Content: fmt.Sprintf("You are specialist pass %s. %s Return JSON {\"findings\":[{\"severity\":\"P0|P1|P2|P3\",\"category\":\"...\",\"ruleKey\":\"...\",\"title\":\"...\",\"body\":\"...\",\"path\":\"...\",\"side\":\"RIGHT\",\"startLine\":1,\"line\":1,\"suggestion\":\"...\"}]}.", passName, directive),
			},
			{
				Role:    "user",
				Content: diffPrompt,
			},
		},
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal llm request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.baseURL+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, 0, fmt.Errorf("build llm request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if r.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.apiKey)
	}
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("call llm pass %s: %w", passName, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, 0, fmt.Errorf("llm pass %s returned status %d", passName, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("read llm response: %w", err)
	}
	var parsed chatCompletionResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, 0, fmt.Errorf("decode llm response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return []review.CandidateFinding{}, parsed.Usage.TotalTokens, nil
	}
	findings, err := parseEnvelope(parsed.Choices[0].Message.Content, passName)
	if err != nil {
		return nil, parsed.Usage.TotalTokens, err
	}
	return findings, parsed.Usage.TotalTokens, nil
}

func parseEnvelope(content, passName string) ([]review.CandidateFinding, error) {
	trimmed := strings.TrimSpace(content)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)

	var env llmFindingsEnvelope
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return nil, fmt.Errorf("decode llm findings JSON for %s: %w", passName, err)
	}
	for idx := range env.Findings {
		env.Findings[idx].Source = passName
	}
	return env.Findings, nil
}

func formatFilesForPrompt(files []review.DiffFile) string {
	var builder strings.Builder
	for _, file := range files {
		fmt.Fprintf(&builder, "FILE: %s\n", file.Path)
		for _, hunk := range file.Hunks {
			fmt.Fprintf(&builder, "%s\n", hunk.Header)
			for _, line := range hunk.Lines {
				num := line.NewLine
				if line.Kind == review.LineDel {
					num = line.OldLine
				}
				fmt.Fprintf(&builder, "%s:%d:%s\n", line.Kind, num, line.Content)
			}
		}
	}
	return builder.String()
}
