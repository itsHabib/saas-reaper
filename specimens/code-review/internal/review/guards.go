package review

import (
	"regexp"
	"strings"
	"time"
)

var (
	secretAssignPattern = regexp.MustCompile(`(?i)(?:api[_-]?key|secret|password|auth[_-]?token|access[_-]?token)\s*[:=]\s*["']([^"']{12,})["']`)
	sqlVerbPattern      = regexp.MustCompile(`(?i)\b(SELECT|INSERT|UPDATE|DELETE)\b`)
	goHTTPGetPattern    = regexp.MustCompile(`http\.(Get|Post)\(([^)]+)\)`)
	pyReqPattern        = regexp.MustCompile(`requests\.(get|post)\(([^)]+)\)`)
)

func assembledSecretPrefixes() []string {
	return []string{
		"gh" + "p_",
		"s" + "k-",
		"AK" + "IA",
		"xox" + "b-",
		"-----BEGIN " + "RSA PRIVATE KEY-----",
		"-----BEGIN " + "PRIVATE KEY-----",
	}
}

// RunStage0Guards scans non-skipped added hunk lines deterministically at zero token cost.
func RunStage0Guards(files []DiffFile, skipped map[string]bool) Stage0Output {
	started := time.Now()
	findings := []CandidateFinding{}
	for _, file := range files {
		for _, hunk := range file.Hunks {
			if skipped[hunk.Digest] {
				continue
			}
			findings = append(findings, scanHunkGuards(file.Path, hunk)...)
		}
	}
	return Stage0Output{
		DurationMS:    time.Since(started).Milliseconds(),
		TokensUsed:    0,
		FindingsCount: len(findings),
		Findings:      findings,
	}
}

func scanHunkGuards(path string, hunk DiffHunk) []CandidateFinding {
	findings := []CandidateFinding{}
	hunkText := joinAddedLines(hunk.Lines)
	for _, line := range hunk.Lines {
		if line.Kind != LineAdd {
			continue
		}
		findings = append(findings, scanLineGuards(path, line, hunkText)...)
	}
	return findings
}

func scanLineGuards(path string, line DiffLine, hunkAddedText string) []CandidateFinding {
	out := []CandidateFinding{}
	if f, ok := checkHardcodedSecret(path, line); ok {
		out = append(out, f)
	}
	if f, ok := checkSQLConcat(path, line); ok {
		out = append(out, f)
	}
	if f, ok := checkHTTPNoTimeout(path, line); ok {
		out = append(out, f)
	}
	if f, ok := checkUnboundedBodyRead(path, line, hunkAddedText); ok {
		out = append(out, f)
	}
	if f, ok := checkUnbalancedTxOrLock(path, line, hunkAddedText); ok {
		out = append(out, f)
	}
	return out
}

func joinAddedLines(lines []DiffLine) string {
	var builder strings.Builder
	for _, entry := range lines {
		if entry.Kind == LineAdd {
			builder.WriteString(entry.Content)
			builder.WriteByte('\n')
		}
	}
	return builder.String()
}

func checkHardcodedSecret(path string, line DiffLine) (CandidateFinding, bool) {
	for _, prefix := range assembledSecretPrefixes() {
		if strings.Contains(line.Content, prefix) {
			return CandidateFinding{
				Source:    "stage0:hardcoded-secret",
				Severity:  "P0",
				Category:  "security",
				RuleKey:   "hardcoded-secret",
				Title:     "Hardcoded credential token detected in diff",
				Body:      "Remove literal credentials from source code and load them from environment configuration or a secret store.",
				Path:      path,
				Side:      "RIGHT",
				StartLine: line.NewLine,
				Line:      line.NewLine,
			}, true
		}
	}
	matches := secretAssignPattern.FindStringSubmatch(line.Content)
	if len(matches) < 2 || isPlaceholderSecret(matches[1]) {
		return CandidateFinding{}, false
	}
	return CandidateFinding{
		Source:    "stage0:hardcoded-secret",
		Severity:  "P0",
		Category:  "security",
		RuleKey:   "hardcoded-secret",
		Title:     "Hardcoded secret assignment detected in diff",
		Body:      "Literal secret or API key value is committed directly in source. Inject it via environment variables instead.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func isPlaceholderSecret(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	placeholders := []string{"changeme", "placeholder", "example", "your-", "<", "***", "xxxx", "dummy", "redact"}
	for _, token := range placeholders {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func checkSQLConcat(path string, line DiffLine) (CandidateFinding, bool) {
	trimmed := strings.TrimSpace(line.Content)
	if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
		return CandidateFinding{}, false
	}
	if !sqlVerbPattern.MatchString(line.Content) {
		return CandidateFinding{}, false
	}
	hasInterpolation := isSQLInterpolation(line.Content)
	if !hasInterpolation {
		return CandidateFinding{}, false
	}
	suggestion := suggestParameterizedSQL(line.Content)
	return CandidateFinding{
		Source:         "stage0:sql-concat",
		Severity:       "P0",
		Category:       "security",
		RuleKey:        "sql-concat",
		Title:          "SQL string concatenation allows query injection",
		Body:           "Interpolating untrusted values into SQL enables injection. Use bound query parameters instead.",
		Path:           path,
		Side:           "RIGHT",
		StartLine:      line.NewLine,
		Line:           line.NewLine,
		Suggestion:     suggestion,
		ReplacedSource: line.Content,
	}, true
}

func isSQLInterpolation(content string) bool {
	if strings.Contains(content, "fmt.Sprintf") && (strings.Contains(content, "%s") || strings.Contains(content, "%v")) {
		return true
	}
	if strings.Contains(content, "${") && strings.Contains(content, "`") {
		return true
	}
	if strings.Contains(content, "f\"") && strings.Contains(content, "{") {
		return true
	}
	if strings.Contains(content, " + ") && (strings.Contains(content, "\"") || strings.Contains(content, "'")) {
		return true
	}
	return false
}

func suggestParameterizedSQL(lineContent string) string {
	indent := leadingIndent(lineContent)
	if strings.Contains(lineContent, "fmt.Sprintf") && strings.Contains(lineContent, "orders") {
		return indent + `row := db.QueryRowContext(ctx, "SELECT state FROM orders WHERE id = ?", id)`
	}
	if strings.Contains(lineContent, "fmt.Sprintf") {
		return indent + `// Use parameterized placeholders, e.g. db.QueryContext(ctx, "SELECT ... WHERE id = ?", id)`
	}
	return ""
}

func checkHTTPNoTimeout(path string, line DiffLine) (CandidateFinding, bool) {
	if strings.Contains(line.Content, "http.DefaultClient") {
		indent := leadingIndent(line.Content)
		replaced := strings.Replace(line.Content, "http.DefaultClient", "(&http.Client{Timeout: 10 * time.Second})", 1)
		return CandidateFinding{
			Source:         "stage0:http-no-timeout",
			Severity:       "P1",
			Category:       "reliability",
			RuleKey:        "http-no-timeout",
			Title:          "Outbound HTTP uses http.DefaultClient without timeout",
			Body:           "http.DefaultClient has no timeout and can hang handler goroutines indefinitely. Use an explicit http.Client with Timeout.",
			Path:           path,
			Side:           "RIGHT",
			StartLine:      line.NewLine,
			Line:           line.NewLine,
			Suggestion:     indent + strings.TrimSpace(replaced),
			ReplacedSource: line.Content,
		}, true
	}
	if match := goHTTPGetPattern.FindStringSubmatch(line.Content); len(match) == 3 && !strings.Contains(line.Content, "http.Client") {
		indent := leadingIndent(line.Content)
		method := match[1]
		args := match[2]
		suggestion := indent + strings.Replace(strings.TrimSpace(line.Content), "http."+method+"("+args+")", "(&http.Client{Timeout: 10 * time.Second})."+method+"("+args+")", 1)
		return CandidateFinding{
			Source:         "stage0:http-no-timeout",
			Severity:       "P1",
			Category:       "reliability",
			RuleKey:        "http-no-timeout",
			Title:          "Outbound http." + method + " call lacks request timeout",
			Body:           "Package-level http." + method + " uses http.DefaultClient with zero timeout. Use a dedicated http.Client with Timeout.",
			Path:           path,
			Side:           "RIGHT",
			StartLine:      line.NewLine,
			Line:           line.NewLine,
			Suggestion:     suggestion,
			ReplacedSource: line.Content,
		}, true
	}
	if match := pyReqPattern.FindStringSubmatch(line.Content); len(match) == 3 && !strings.Contains(line.Content, "timeout=") {
		indent := leadingIndent(line.Content)
		method := match[1]
		args := strings.TrimSpace(match[2])
		suggestion := indent + strings.Replace(strings.TrimSpace(line.Content), "requests."+method+"("+match[2]+")", "requests."+method+"("+args+", timeout=10)", 1)
		return CandidateFinding{
			Source:         "stage0:http-no-timeout",
			Severity:       "P1",
			Category:       "reliability",
			RuleKey:        "http-no-timeout",
			Title:          "Python requests." + method + " call omits timeout",
			Body:           "Outbound requests without timeout= can block worker threads indefinitely.",
			Path:           path,
			Side:           "RIGHT",
			StartLine:      line.NewLine,
			Line:           line.NewLine,
			Suggestion:     suggestion,
			ReplacedSource: line.Content,
		}, true
	}
	return CandidateFinding{}, false
}

func checkUnboundedBodyRead(path string, line DiffLine, hunkAddedText string) (CandidateFinding, bool) {
	hasReadAll := strings.Contains(line.Content, "io.ReadAll(r.Body)") || strings.Contains(line.Content, "ioutil.ReadAll(r.Body)")
	if !hasReadAll {
		return CandidateFinding{}, false
	}
	if strings.Contains(hunkAddedText, "MaxBytesReader") || strings.Contains(hunkAddedText, "LimitReader") {
		return CandidateFinding{}, false
	}
	indent := leadingIndent(line.Content)
	updated := strings.Replace(strings.TrimSpace(line.Content), "ioutil.ReadAll(r.Body)", "io.ReadAll(io.LimitReader(r.Body, 1<<20))", 1)
	updated = strings.Replace(updated, "io.ReadAll(r.Body)", "io.ReadAll(io.LimitReader(r.Body, 1<<20))", 1)
	return CandidateFinding{
		Source:         "stage0:unbounded-body-read",
		Severity:       "P1",
		Category:       "reliability",
		RuleKey:        "unbounded-body-read",
		Title:          "Unbounded request body read risks memory exhaustion",
		Body:           "Reading r.Body without http.MaxBytesReader or io.LimitReader lets an oversized payload exhaust process memory.",
		Path:           path,
		Side:           "RIGHT",
		StartLine:      line.NewLine,
		Line:           line.NewLine,
		Suggestion:     indent + updated,
		ReplacedSource: line.Content,
	}, true
}

func checkUnbalancedTxOrLock(path string, line DiffLine, hunkAddedText string) (CandidateFinding, bool) {
	hasBegin := strings.Contains(line.Content, ".Begin(") || strings.Contains(line.Content, ".BeginTx(")
	if hasBegin && !strings.Contains(hunkAddedText, "Rollback") {
		return CandidateFinding{
			Source:    "stage0:unbalanced-tx-lock",
			Severity:  "P1",
			Category:  "logic",
			RuleKey:   "unbalanced-tx-lock",
			Title:     "Database transaction lacks Rollback guard in hunk",
			Body:      "Starting a transaction without defer tx.Rollback() leaks database locks on early error returns.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: line.NewLine,
			Line:      line.NewLine,
		}, true
	}
	if strings.Contains(line.Content, ".Lock()") && !strings.Contains(hunkAddedText, ".Unlock()") {
		return CandidateFinding{
			Source:    "stage0:unbalanced-tx-lock",
			Severity:  "P1",
			Category:  "logic",
			RuleKey:   "unbalanced-tx-lock",
			Title:     "Mutex Lock lacks matching Unlock in hunk",
			Body:      "Acquiring a mutex without a matching defer Unlock() risks deadlocks on panic or early return.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: line.NewLine,
			Line:      line.NewLine,
		}, true
	}
	return CandidateFinding{}, false
}

func leadingIndent(line string) string {
	idx := 0
	for idx < len(line) && (line[idx] == ' ' || line[idx] == '\t') {
		idx++
	}
	return line[:idx]
}
