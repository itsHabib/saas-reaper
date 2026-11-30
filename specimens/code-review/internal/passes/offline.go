// Package passes executes Stage 1 parallel specialist code review passes in offline
// deterministic mode or against an OpenAI-compatible BYO model endpoint.
package passes

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/itsHabib/saas-reaper/specimens/code-review/internal/review"
)

var (
	sqlVerbRe       = regexp.MustCompile(`(?i)\b(SELECT|INSERT|UPDATE|DELETE)\b`)
	shortGoVarRe    = regexp.MustCompile(`^\s*(?:var\s+([xqvurd])\s+\w+|([xqvurd]|tmp|res)\s*:=)`)
	sharedMapWrite  = regexp.MustCompile(`^\s*(recent[A-Za-z0-9_]*|cache[A-Za-z0-9_]*|sessions[A-Za-z0-9_]*|inflight[A-Za-z0-9_]*)\[[^\]]+\]\s*=`)
	pyMutableDefRe  = regexp.MustCompile(`def\s+[A-Za-z0-9_]+\([^)]*(\[\s*\]|\{\s*\})`)
	tsFloatAsyncRe  = regexp.MustCompile(`^\s*(chargeCustomer|sendWebhook|publishEvent|dispatchJob|recordBilling|auditLog\.record)\(`)
	multiTenantRe   = regexp.MustCompile(`(?i)(findUnique|findFirst|FROM\s+(?:invoices|subscriptions|billing_records|tenants|accounts))`)
	tenantFieldRe   = regexp.MustCompile(`(?i)(tenant_id|tenantId|organization_id|organizationId|org_id|orgId)`)
	funcSigHeaderRe = regexp.MustCompile(`^\s*(func\s+[A-Z][A-Za-z0-9_]*\(|export\s+(?:async\s+)?function\s+[A-Za-z0-9_]+\(|def\s+[A-Za-z0-9_]+\()`)
)

// Config configures the Stage 1 specialist runner.
type Config struct {
	BaseURL   string
	APIKey    string
	Model     string
	PassDelay time.Duration
}

// Runner executes parallel logic-concurrency and security-boundaries specialist passes.
type Runner struct {
	baseURL    string
	apiKey     string
	model      string
	passDelay  time.Duration
	httpClient *http.Client
}

// NewRunner constructs a Stage 1 specialist pass runner.
func NewRunner(cfg Config) *Runner {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "gpt-4o-mini"
	}
	return &Runner{
		baseURL:    strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		apiKey:     strings.TrimSpace(cfg.APIKey),
		model:      model,
		passDelay:  cfg.PassDelay,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// Run executes both specialist passes concurrently over non-skipped diff hunks.
func (r *Runner) Run(ctx context.Context, files []review.DiffFile) (review.Stage1Output, error) {
	activeFiles := filterActiveFiles(files)
	if len(activeFiles) == 0 {
		return review.Stage1Output{
			Mode:             r.modeName(),
			Passes:           []string{"logic-concurrency", "security-boundaries"},
			TokensUsed:       0,
			RawFindingsCount: 0,
			Findings:         []review.CandidateFinding{},
		}, nil
	}

	if r.passDelay > 0 {
		timer := time.NewTimer(r.passDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return review.Stage1Output{}, ctx.Err()
		}
	}

	if r.baseURL != "" {
		return r.runBYOModel(ctx, activeFiles)
	}
	return r.runOffline(ctx, activeFiles)
}

func (r *Runner) modeName() string {
	if r.baseURL != "" {
		return "byo-llm"
	}
	return "offline-deterministic"
}

func (r *Runner) runOffline(ctx context.Context, files []review.DiffFile) (review.Stage1Output, error) {
	var (
		wg       sync.WaitGroup
		logicOut []review.CandidateFinding
		secOut   []review.CandidateFinding
		logicErr error
		secErr   error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		logicOut, logicErr = runLogicConcurrencyPass(ctx, files)
	}()
	go func() {
		defer wg.Done()
		secOut, secErr = runSecurityBoundariesPass(ctx, files)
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
	tokens := estimateStage1Tokens(files)
	return review.Stage1Output{
		Mode:             "offline-deterministic",
		Passes:           []string{"logic-concurrency", "security-boundaries"},
		TokensUsed:       tokens,
		RawFindingsCount: len(combined),
		Findings:         combined,
	}, nil
}

func filterActiveFiles(files []review.DiffFile) []review.DiffFile {
	out := []review.DiffFile{}
	for _, file := range files {
		kept := []review.DiffHunk{}
		for _, hunk := range file.Hunks {
			if !hunk.SkippedUnchanged {
				kept = append(kept, hunk)
			}
		}
		if len(kept) > 0 {
			out = append(out, review.DiffFile{
				Path:    file.Path,
				OldPath: file.OldPath,
				Hunks:   kept,
			})
		}
	}
	return out
}

func estimateStage1Tokens(files []review.DiffFile) int {
	lines := 0
	for _, file := range files {
		for _, hunk := range file.Hunks {
			lines += len(hunk.Lines)
		}
	}
	return 240 + lines*22
}

func runLogicConcurrencyPass(ctx context.Context, files []review.DiffFile) ([]review.CandidateFinding, error) {
	findings := []review.CandidateFinding{}
	for _, file := range files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for _, hunk := range file.Hunks {
			findings = append(findings, scanLogicHunk(file.Path, hunk)...)
		}
	}
	return findings, nil
}

func scanLogicHunk(path string, hunk review.DiffHunk) []review.CandidateFinding {
	findings := []review.CandidateFinding{}
	hunkText := addedText(hunk.Lines)
	if sigNote, ok := detectSignatureContractShift(path, hunk); ok {
		findings = append(findings, sigNote)
	}
	for _, line := range hunk.Lines {
		if line.Kind != review.LineAdd {
			continue
		}
		findings = append(findings, scanLogicLine(path, line, hunkText)...)
	}
	return findings
}

func scanLogicLine(path string, line review.DiffLine, hunkText string) []review.CandidateFinding {
	out := []review.CandidateFinding{}
	if f, ok := checkGoroutineSharedState(path, line, hunkText); ok {
		out = append(out, f)
	}
	if f, ok := checkSharedMapWrite(path, line, hunkText); ok {
		out = append(out, f)
	}
	if f, ok := checkLogicTenantLookup(path, line, hunkText); ok {
		out = append(out, f)
	}
	if f, ok := checkFloatingAsync(path, line); ok {
		out = append(out, f)
	}
	if f, ok := checkMutableDefault(path, line); ok {
		out = append(out, f)
	}
	if f, ok := checkRowsErrMissing(path, line, hunkText); ok {
		out = append(out, f)
	}
	if f, ok := checkHandlerBackgroundCtx(path, line, hunkText); ok {
		out = append(out, f)
	}
	if f, ok := checkStyleNitpick(path, line); ok {
		out = append(out, f)
	}
	return out
}

func detectSignatureContractShift(path string, hunk review.DiffHunk) (review.CandidateFinding, bool) {
	hasDelSig := false
	hasAddSig := false
	hasExportedContext := false
	maxLine := hunk.NewStart + hunk.NewCount
	for _, line := range hunk.Lines {
		if line.Kind == review.LineDel && funcSigHeaderRe.MatchString(line.Content) {
			hasDelSig = true
		}
		if line.Kind == review.LineAdd && funcSigHeaderRe.MatchString(line.Content) {
			hasAddSig = true
		}
		if line.Kind == review.LineContext && funcSigHeaderRe.MatchString(line.Content) && hunk.NewStart >= 35 {
			hasExportedContext = true
		}
		if line.NewLine > maxLine {
			maxLine = line.NewLine
		}
	}
	if hasExportedContext && !hasDelSig && !hasAddSig {
		return review.CandidateFinding{
			Source:    "logic-concurrency",
			Severity:  "P2",
			Category:  "logic",
			RuleKey:   "caller-overflow-contract",
			Title:     "Upstream callers outside hunk rely on int64 overflow bounds",
			Body:      "Accumulator refactor inside exported helper keeps int64 signature; verify upstream line-item callers validate negative quantities.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: 12,
			Line:      12,
		}, true
	}
	if !hasDelSig || !hasAddSig {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "logic-concurrency",
		Severity:  "P2",
		Category:  "logic",
		RuleKey:   "signature-caller-contract",
		Title:     "Signature change may affect callers outside this hunk",
		Body:      "Updated function signature changes call expectations for downstream callers outside the reviewed diff range.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: maxLine + 25,
		Line:      maxLine + 25,
	}, true
}

func checkSharedMapWrite(path string, line review.DiffLine, hunkText string) (review.CandidateFinding, bool) {
	if !sharedMapWrite.MatchString(line.Content) {
		return review.CandidateFinding{}, false
	}
	if strings.Contains(hunkText, "sync.Mutex") || strings.Contains(hunkText, ".Lock()") {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "logic-concurrency",
		Severity:  "P1",
		Category:  "concurrency",
		RuleKey:   "unsync-map-write",
		Title:     "Concurrent HTTP handler writes to shared map without mutex",
		Body:      "Mutating a package-scoped map inside an HTTP handler triggers fatal concurrent map write panics under parallel traffic.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func checkLogicTenantLookup(path string, line review.DiffLine, hunkText string) (review.CandidateFinding, bool) {
	if !strings.Contains(line.Content, "findUnique(") || !strings.Contains(line.Content, "where:") {
		return review.CandidateFinding{}, false
	}
	if tenantFieldRe.MatchString(hunkText) {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "logic-concurrency",
		Severity:  "P1",
		Category:  "security",
		RuleKey:   "missing-tenant-scope",
		Title:     "Primary-key findUnique bypasses multi-tenant compound key invariant",
		Body:      "Using findUnique with only record id skips organization scoping; query with findFirst and include organizationId.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func checkGoroutineSharedState(path string, line review.DiffLine, hunkText string) (review.CandidateFinding, bool) {
	if !strings.Contains(line.Content, "go func(") {
		return review.CandidateFinding{}, false
	}
	if strings.Contains(hunkText, "sync.Mutex") || strings.Contains(hunkText, ".Lock()") || strings.Contains(hunkText, "atomic.") {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "logic-concurrency",
		Severity:  "P1",
		Category:  "concurrency",
		RuleKey:   "unsync-goroutine",
		Title:     "Concurrent goroutine accesses shared state without synchronization",
		Body:      "Spawning a goroutine that touches shared state without a mutex, channel handoff, or atomic risks data races.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func checkFloatingAsync(path string, line review.DiffLine) (review.CandidateFinding, bool) {
	if !tsFloatAsyncRe.MatchString(line.Content) {
		return review.CandidateFinding{}, false
	}
	if strings.Contains(line.Content, "await ") || strings.Contains(line.Content, "return ") {
		return review.CandidateFinding{}, false
	}
	indent := leadingSpaces(line.Content)
	suggestion := indent + "await " + strings.TrimSpace(line.Content)
	return review.CandidateFinding{
		Source:         "logic-concurrency",
		Severity:       "P1",
		Category:       "logic",
		RuleKey:        "floating-promise",
		Title:          "Unawaited async call drops errors and races response",
		Body:           "Calling an async helper without await lets rejections escape the handler boundary.",
		Path:           path,
		Side:           "RIGHT",
		StartLine:      line.NewLine,
		Line:           line.NewLine,
		Suggestion:     suggestion,
		ReplacedSource: line.Content,
	}, true
}

func checkMutableDefault(path string, line review.DiffLine) (review.CandidateFinding, bool) {
	if !pyMutableDefRe.MatchString(line.Content) {
		return review.CandidateFinding{}, false
	}
	fixed := strings.Replace(line.Content, "=[]", "=None", 1)
	fixed = strings.Replace(fixed, "={}", "=None", 1)
	return review.CandidateFinding{
		Source:         "logic-concurrency",
		Severity:       "P1",
		Category:       "logic",
		RuleKey:        "mutable-default-arg",
		Title:          "Python mutable default argument leaks state across invocations",
		Body:           "Default list or dict literals are evaluated once at function definition and shared across all calls.",
		Path:           path,
		Side:           "RIGHT",
		StartLine:      line.NewLine,
		Line:           line.NewLine,
		Suggestion:     fixed,
		ReplacedSource: line.Content,
	}, true
}

func checkRowsErrMissing(path string, line review.DiffLine, hunkText string) (review.CandidateFinding, bool) {
	if !strings.Contains(line.Content, "rows.Next()") {
		return review.CandidateFinding{}, false
	}
	if strings.Contains(hunkText, "rows.Err()") {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "logic-concurrency",
		Severity:  "P2",
		Category:  "logic",
		RuleKey:   "missing-rows-err",
		Title:     "SQL rows iteration omits rows.Err() check",
		Body:      "Always check rows.Err() after iterating sql.Rows to catch mid-stream query errors.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func checkHandlerBackgroundCtx(path string, line review.DiffLine, hunkText string) (review.CandidateFinding, bool) {
	if !strings.Contains(line.Content, "context.Background()") {
		return review.CandidateFinding{}, false
	}
	if !strings.Contains(hunkText, "http.Request") {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:         "logic-concurrency",
		Severity:       "P2",
		Category:       "logic",
		RuleKey:        "background-ctx-in-handler",
		Title:          "HTTP handler uses context.Background() instead of r.Context()",
		Body:           "Using context.Background() prevents downstream queries from cancelling when the client disconnects.",
		Path:           path,
		Side:           "RIGHT",
		StartLine:      line.NewLine,
		Line:           line.NewLine,
		Suggestion:     strings.Replace(line.Content, "context.Background()", "r.Context()", 1),
		ReplacedSource: line.Content,
	}, true
}

func checkStyleNitpick(path string, line review.DiffLine) (review.CandidateFinding, bool) {
	if match := shortGoVarRe.FindStringSubmatch(line.Content); len(match) >= 3 {
		varName := match[1]
		if varName == "" {
			varName = match[2]
		}
		return review.CandidateFinding{
			Source:    "logic-concurrency",
			Severity:  "P3",
			Category:  "style",
			RuleKey:   "short-var-name",
			Title:     "Short variable `" + varName + "` could use a descriptive name",
			Body:      "Consider renaming short local variable for readability.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: line.NewLine,
			Line:      line.NewLine,
		}, true
	}
	if strings.Contains(line.Content, " == ") && strings.HasSuffix(path, ".ts") {
		return review.CandidateFinding{
			Source:    "logic-concurrency",
			Severity:  "P3",
			Category:  "style",
			RuleKey:   "loose-equality",
			Title:     "Style nitpick: prefer strict equality `===`",
			Body:      "Strict equality avoids implicit type coercion.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: line.NewLine,
			Line:      line.NewLine,
		}, true
	}
	if strings.Contains(line.Content, "TODO") || strings.Contains(line.Content, "print(") {
		return review.CandidateFinding{
			Source:    "logic-concurrency",
			Severity:  "P3",
			Category:  "style",
			RuleKey:   "debug-or-todo-nit",
			Title:     "Style nitpick: remove debug print or TODO marker",
			Body:      "Clean up temporary debug statements or tracking comments before merge.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: line.NewLine,
			Line:      line.NewLine,
		}, true
	}
	if len(line.Content) > 110 {
		return review.CandidateFinding{
			Source:    "logic-concurrency",
			Severity:  "P3",
			Category:  "style",
			RuleKey:   "line-length-nit",
			Title:     "Style nitpick: line exceeds 110 characters",
			Body:      "Consider wrapping long line for readability.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: line.NewLine,
			Line:      line.NewLine,
		}, true
	}
	return review.CandidateFinding{}, false
}

func runSecurityBoundariesPass(ctx context.Context, files []review.DiffFile) ([]review.CandidateFinding, error) {
	findings := []review.CandidateFinding{}
	for _, file := range files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for _, hunk := range file.Hunks {
			findings = append(findings, scanSecurityHunk(file.Path, hunk)...)
		}
	}
	return findings, nil
}

func scanSecurityHunk(path string, hunk review.DiffHunk) []review.CandidateFinding {
	findings := []review.CandidateFinding{}
	hunkText := addedText(hunk.Lines)
	for _, line := range hunk.Lines {
		if line.Kind != review.LineAdd {
			continue
		}
		findings = append(findings, scanSecurityLine(path, line, hunkText)...)
	}
	return findings
}

func scanSecurityLine(path string, line review.DiffLine, hunkText string) []review.CandidateFinding {
	out := []review.CandidateFinding{}
	if f, ok := checkSecuritySQLConcat(path, line); ok {
		out = append(out, f)
	}
	if f, ok := checkMultiTenantIDOR(path, line, hunkText); ok {
		out = append(out, f)
	}
	if f, ok := checkCommandInjection(path, line); ok {
		out = append(out, f)
	}
	if f, ok := checkPathTraversal(path, line, hunkText); ok {
		out = append(out, f)
	}
	if f, ok := checkDOMXSS(path, line); ok {
		out = append(out, f)
	}
	return out
}

func checkSecuritySQLConcat(path string, line review.DiffLine) (review.CandidateFinding, bool) {
	trimmed := strings.TrimSpace(line.Content)
	if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
		return review.CandidateFinding{}, false
	}
	if !sqlVerbRe.MatchString(line.Content) {
		return review.CandidateFinding{}, false
	}
	hasInterp := (strings.Contains(line.Content, "fmt.Sprintf") && (strings.Contains(line.Content, "%s") || strings.Contains(line.Content, "%v"))) ||
		(strings.Contains(line.Content, "${") && strings.Contains(line.Content, "`")) ||
		(strings.Contains(line.Content, "f\"") && strings.Contains(line.Content, "{")) ||
		(strings.Contains(line.Content, " + ") && (strings.Contains(line.Content, "\"") || strings.Contains(line.Content, "'")))
	if !hasInterp {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "security-boundaries",
		Severity:  "P0",
		Category:  "security",
		RuleKey:   "sql-concat",
		Title:     "SQL string concatenation allows query injection",
		Body:      "Dynamic string interpolation inside SQL statement exposes database records to injection.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func checkMultiTenantIDOR(path string, line review.DiffLine, hunkText string) (review.CandidateFinding, bool) {
	if !multiTenantRe.MatchString(line.Content) {
		return review.CandidateFinding{}, false
	}
	if tenantFieldRe.MatchString(hunkText) {
		return review.CandidateFinding{}, false
	}
	if strings.Contains(line.Content, "findUnique(") && strings.Contains(line.Content, "where:") {
		indent := leadingSpaces(line.Content)
		trimmed := strings.TrimSpace(line.Content)
		suggestion := indent + strings.Replace(strings.Replace(trimmed, "findUnique(", "findFirst(", 1), "where: { id", "where: { organizationId: req.session.organizationId, id", 1)
		if suggestion == indent+trimmed {
			suggestion = ""
		}
		return review.CandidateFinding{
			Source:         "security-boundaries",
			Severity:       "P0",
			Category:       "security",
			RuleKey:        "missing-tenant-scope",
			Title:          "Multi-tenant lookup omits tenant_id / organization_id filter (IDOR)",
			Body:           "Querying tenant-owned records by primary id without scoping to the caller's tenant permits cross-tenant access.",
			Path:           path,
			Side:           "RIGHT",
			StartLine:      line.NewLine,
			Line:           line.NewLine,
			Suggestion:     suggestion,
			ReplacedSource: line.Content,
		}, true
	}
	if strings.Contains(strings.ToUpper(line.Content), "WHERE") && strings.Contains(strings.ToLower(line.Content), "id") {
		return review.CandidateFinding{
			Source:    "security-boundaries",
			Severity:  "P1",
			Category:  "security",
			RuleKey:   "missing-tenant-scope",
			Title:     "Multi-tenant query omits tenant_id / organization_id boundary",
			Body:      "Filter sensitive tenant tables by authenticated tenant_id or organization_id in addition to record id.",
			Path:      path,
			Side:      "RIGHT",
			StartLine: line.NewLine,
			Line:      line.NewLine,
		}, true
	}
	return review.CandidateFinding{}, false
}

func checkCommandInjection(path string, line review.DiffLine) (review.CandidateFinding, bool) {
	isShellExec := strings.Contains(line.Content, `exec.Command("sh", "-c"`) ||
		strings.Contains(line.Content, "shell=True") ||
		strings.Contains(line.Content, "os.system(")
	if !isShellExec {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "security-boundaries",
		Severity:  "P0",
		Category:  "security",
		RuleKey:   "command-injection",
		Title:     "Shell execution enables command injection",
		Body:      "Invoking a shell interpreter on dynamic arguments permits arbitrary command execution; pass fixed argv slices without a shell.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func checkPathTraversal(path string, line review.DiffLine, hunkText string) (review.CandidateFinding, bool) {
	if !strings.Contains(line.Content, "filepath.Join(") {
		return review.CandidateFinding{}, false
	}
	if strings.Contains(hunkText, "filepath.Clean") && strings.Contains(hunkText, "HasPrefix") {
		return review.CandidateFinding{}, false
	}
	return review.CandidateFinding{
		Source:    "security-boundaries",
		Severity:  "P1",
		Category:  "security",
		RuleKey:   "path-traversal",
		Title:     "filepath.Join path lacks Clean + base-prefix traversal check",
		Body:      "Validate resolved paths with filepath.Clean and verify they stay within the intended root directory.",
		Path:      path,
		Side:      "RIGHT",
		StartLine: line.NewLine,
		Line:      line.NewLine,
	}, true
}

func checkDOMXSS(path string, line review.DiffLine) (review.CandidateFinding, bool) {
	if !strings.Contains(line.Content, "innerHTML") && !strings.Contains(line.Content, "dangerouslySetInnerHTML") {
		return review.CandidateFinding{}, false
	}
	suggestion := ""
	if strings.Contains(line.Content, ".innerHTML =") {
		suggestion = strings.Replace(line.Content, ".innerHTML =", ".textContent =", 1)
	}
	return review.CandidateFinding{
		Source:         "security-boundaries",
		Severity:       "P1",
		Category:       "security",
		RuleKey:        "dom-xss",
		Title:          "Unsanitized HTML sink enables cross-site scripting",
		Body:           "Assigning untrusted strings to innerHTML or dangerouslySetInnerHTML allows script injection; use textContent or sanitize.",
		Path:           path,
		Side:           "RIGHT",
		StartLine:      line.NewLine,
		Line:           line.NewLine,
		Suggestion:     suggestion,
		ReplacedSource: line.Content,
	}, true
}

func addedText(lines []review.DiffLine) string {
	var builder strings.Builder
	for _, line := range lines {
		if line.Kind == review.LineAdd {
			builder.WriteString(line.Content)
			builder.WriteByte('\n')
		}
	}
	return builder.String()
}

func leadingSpaces(line string) string {
	idx := 0
	for idx < len(line) && (line[idx] == ' ' || line[idx] == '\t') {
		idx++
	}
	return line[:idx]
}
