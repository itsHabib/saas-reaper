package review

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// JudgeInput supplies parsed diff, delta plan, Stage 0/1 outputs, and prior threads to Stage 2.
type JudgeInput struct {
	Repo        string
	PRNumber    int
	HeadSHA     string
	Parsed      ParsedDiff
	Delta       DeltaPlan
	Stage0      Stage0Output
	Stage1      Stage1Output
	MinSeverity string
	OpenThreads []ThreadRecord
}

type mergedGroup struct {
	severity   string
	category   string
	ruleKey    string
	title      string
	body       string
	path       string
	side       string
	startLine  int
	line       int
	sources    []string
	suggestion string
	replaced   string
}

// JudgeReview runs Stage 2 Signal Judge: deduplication, corroboration, severity gating,
// suggestion verification, out-of-hunk promotion, and GitHub payload construction.
func JudgeReview(input JudgeInput) Report {
	minSev := normalizeSeverity(input.MinSeverity)
	if minSev == "" {
		minSev = "P2"
	}
	allCandidates := make([]CandidateFinding, 0, len(input.Stage0.Findings)+len(input.Stage1.Findings))
	allCandidates = append(allCandidates, input.Stage0.Findings...)
	allCandidates = append(allCandidates, input.Stage1.Findings...)

	kept, suppressed := filterBySeverity(allCandidates, minSev)
	groups := mergeCandidates(kept)
	published, notes, verifiedCount, corroboratedCount := classifyAndVerify(input.Parsed, groups)
	resolved, openAfter := countAndResolveThreads(input.Delta, input.OpenThreads, published, notes, input.HeadSHA)
	published = appendCarriedSkippedThreads(input.Parsed, input.Delta, input.OpenThreads, minSev, published)

	gate, gateReason := computeGate(published, notes, corroboratedCount)
	walkthrough := buildWalkthrough(input.Parsed, input.Delta, published, notes, resolved)
	mermaid := buildMermaid(input.Repo, input.Parsed, published, notes)
	payload := buildGitHubPayload(gate, gateReason, walkthrough, mermaid, published, notes, resolved)

	return Report{
		Repo:                input.Repo,
		PRNumber:            input.PRNumber,
		HeadSHA:             input.HeadSHA,
		Status:              "completed",
		Gate:                gate,
		GateReason:          gateReason,
		Walkthrough:         walkthrough,
		Mermaid:             mermaid,
		Delta:               DeltaSummary{TotalHunks: input.Delta.TotalHunks, ReviewedHunks: input.Delta.ReviewedHunks, SkippedUnchangedHunks: input.Delta.SkippedUnchangedHunks, ResolvedThreads: resolved, OpenThreadsCount: openAfter},
		Stages:              StagesSummary{Stage0Guards: input.Stage0, Stage1Specialists: input.Stage1, Stage2Judge: Stage2Summary{MinSeverity: minSev, PublishedCount: len(published), CorroboratedCount: corroboratedCount, SuppressedNitpicksCount: len(suppressed), OutOfHunkPromotedCount: len(notes), VerifiedSuggestionsCount: verifiedCount}},
		Files:               input.Delta.Files,
		PublishedFindings:   published,
		FileSummaryNotes:    notes,
		SuppressedFindings:  suppressed,
		GitHubReviewPayload: payload,
		CostReceipt:         buildCostReceipt(input.Stage1.TokensUsed, input.Delta.TokensSavedByDelta),
	}
}

func normalizeSeverity(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "P0":
		return "P0"
	case "P1":
		return "P1"
	case "P2":
		return "P2"
	case "P3":
		return "P3"
	default:
		return ""
	}
}

func severityRank(sev string) int {
	switch normalizeSeverity(sev) {
	case "P0":
		return 0
	case "P1":
		return 1
	case "P2":
		return 2
	case "P3":
		return 3
	default:
		return 2
	}
}

func filterBySeverity(candidates []CandidateFinding, minSev string) ([]CandidateFinding, []SuppressedFinding) {
	kept := []CandidateFinding{}
	suppressed := []SuppressedFinding{}
	floorRank := severityRank(minSev)
	for _, cand := range candidates {
		sev := normalizeSeverity(cand.Severity)
		if sev == "" {
			sev = "P2"
		}
		cand.Severity = sev
		if severityRank(sev) > floorRank {
			suppressed = append(suppressed, SuppressedFinding{
				Severity: sev,
				Source:   cand.Source,
				Path:     normalizeDiffPath(cand.Path),
				Line:     cand.Line,
				Title:    cand.Title,
				Reason:   fmt.Sprintf("Suppressed by Stage 2 Signal Judge: severity %s is below floor %s (style bikeshedding)", sev, minSev),
			})
			continue
		}
		kept = append(kept, cand)
	}
	return kept, suppressed
}

func mergeCandidates(candidates []CandidateFinding) []mergedGroup {
	groups := []mergedGroup{}
	for _, cand := range candidates {
		cand.Path = normalizeDiffPath(cand.Path)
		cand.Side = normalizeSide(cand.Side)
		matched := false
		for idx := range groups {
			if sameDefectGroup(groups[idx], cand) {
				mergeIntoGroup(&groups[idx], cand)
				matched = true
				break
			}
		}
		if !matched {
			groups = append(groups, mergedGroup{
				severity:   cand.Severity,
				category:   cand.Category,
				ruleKey:    cand.RuleKey,
				title:      cand.Title,
				body:       cand.Body,
				path:       cand.Path,
				side:       cand.Side,
				startLine:  cand.StartLine,
				line:       cand.Line,
				sources:    []string{cand.Source},
				suggestion: cand.Suggestion,
				replaced:   cand.ReplacedSource,
			})
		}
	}
	for idx := range groups {
		slices.Sort(groups[idx].sources)
		groups[idx].sources = slices.Compact(groups[idx].sources)
	}
	slices.SortFunc(groups, compareMergedGroups)
	return groups
}

func sameDefectGroup(group mergedGroup, cand CandidateFinding) bool {
	if group.path != cand.Path || group.side != cand.Side {
		return false
	}
	if slices.Contains(group.sources, cand.Source) && group.line != cand.Line {
		return false
	}
	lineDelta := group.line - cand.Line
	if lineDelta < 0 {
		lineDelta = -lineDelta
	}
	if group.ruleKey != "" && cand.RuleKey != "" && group.ruleKey == cand.RuleKey && lineDelta <= 2 {
		return true
	}
	return group.category == cand.Category && lineDelta <= 1
}

func mergeIntoGroup(group *mergedGroup, cand CandidateFinding) {
	group.sources = append(group.sources, cand.Source)
	if severityRank(cand.Severity) < severityRank(group.severity) {
		group.severity = cand.Severity
	}
	if group.suggestion == "" && cand.Suggestion != "" {
		group.suggestion = cand.Suggestion
		group.replaced = cand.ReplacedSource
	}
	if len(cand.Body) > len(group.body) {
		group.body = cand.Body
	}
	if group.ruleKey == "" && cand.RuleKey != "" {
		group.ruleKey = cand.RuleKey
	}
}

func compareMergedGroups(left, right mergedGroup) int {
	if len(left.sources) != len(right.sources) {
		return len(right.sources) - len(left.sources)
	}
	leftRank := severityRank(left.severity)
	rightRank := severityRank(right.severity)
	if leftRank != rightRank {
		return leftRank - rightRank
	}
	if left.path != right.path {
		return strings.Compare(left.path, right.path)
	}
	return left.line - right.line
}

func classifyAndVerify(parsed ParsedDiff, groups []mergedGroup) ([]PublishedFinding, []FileSummaryNote, int, int) {
	published := []PublishedFinding{}
	notes := []FileSummaryNote{}
	verifiedCount := 0
	corroboratedCount := 0
	findingSeq := 0

	for _, group := range groups {
		findingSeq++
		id := fmt.Sprintf("F-%d", findingSeq)
		agreement := len(group.sources)
		if agreement >= 2 {
			corroboratedCount++
		}
		coord := ResolveCoordinate(parsed, group.path, group.side, group.startLine, group.line)
		if !coord.InHunk {
			notes = append(notes, FileSummaryNote{
				ID:             id,
				Severity:       group.severity,
				Category:       group.category,
				RuleKey:        group.ruleKey,
				Title:          group.title,
				Body:           fmt.Sprintf("%s Line %d falls outside diff hunks; promoted to PR summary so GitHub review submission never fails with 422.", group.body, group.line),
				Path:           coord.Path,
				OriginalLine:   group.line,
				Sources:        group.sources,
				AgreementCount: agreement,
			})
			continue
		}
		targetLines := TargetLines(parsed, coord.Path, coord.Side, coord.StartLine, coord.Line)
		verifiedSuggestion, ok := verifySuggestion(targetLines, group.suggestion)
		if ok {
			verifiedCount++
		}
		replaced := group.replaced
		if replaced == "" && len(targetLines) > 0 {
			replaced = strings.Join(targetLines, "\n")
		}
		published = append(published, PublishedFinding{
			ID:                 id,
			Severity:           group.severity,
			Category:           group.category,
			RuleKey:            group.ruleKey,
			Title:              group.title,
			Body:               group.body,
			Path:               coord.Path,
			Side:               coord.Side,
			StartLine:          coord.StartLine,
			Line:               coord.Line,
			InHunk:             true,
			Sources:            group.sources,
			AgreementCount:     agreement,
			Suggestion:         verifiedSuggestion,
			SuggestionVerified: ok,
			ReplacedSource:     replaced,
		})
	}
	return published, notes, verifiedCount, corroboratedCount
}

func verifySuggestion(targetLines []string, raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	if !delimitersBalanced(raw) {
		return "", false
	}
	if len(targetLines) == 0 {
		return raw, true
	}
	targetIndent := leadingIndent(targetLines[0])
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	if len(lines) == 1 {
		return targetIndent + strings.TrimLeft(lines[0], " \t"), true
	}
	lines[0] = targetIndent + strings.TrimLeft(lines[0], " \t")
	return strings.Join(lines, "\n"), true
}

func delimitersBalanced(text string) bool {
	stack := make([]rune, 0, 16)
	inQuote := rune(0)
	escaped := false
	for _, ch := range text {
		if stepQuote(ch, &inQuote, &escaped) {
			continue
		}
		if ch == '(' || ch == '[' || ch == '{' {
			stack = append(stack, ch)
			continue
		}
		if !popMatchingDelimiter(&stack, ch) {
			return false
		}
	}
	return inQuote == 0 && len(stack) == 0
}

func stepQuote(ch rune, inQuote *rune, escaped *bool) bool {
	if *inQuote == 0 {
		if ch == '"' || ch == '\'' || ch == '`' {
			*inQuote = ch
			return true
		}
		return false
	}
	if *escaped {
		*escaped = false
		return true
	}
	if ch == '\\' && *inQuote != '`' {
		*escaped = true
		return true
	}
	if ch == *inQuote {
		*inQuote = 0
	}
	return true
}

func popMatchingDelimiter(stack *[]rune, ch rune) bool {
	var expected rune
	switch ch {
	case ')':
		expected = '('
	case ']':
		expected = '['
	case '}':
		expected = '{'
	default:
		return true
	}
	if len(*stack) == 0 || (*stack)[len(*stack)-1] != expected {
		return false
	}
	*stack = (*stack)[:len(*stack)-1]
	return true
}

func countAndResolveThreads(
	delta DeltaPlan,
	openThreads []ThreadRecord,
	published []PublishedFinding,
	notes []FileSummaryNote,
	headSHA string,
) ([]ResolvedThread, int) {
	resolved, remaining := ResolveFixedThreads(delta, openThreads, published, notes, headSHA)
	seen := make(map[string]bool)
	for _, thr := range openThreads {
		if thr.Status != "open" {
			continue
		}
		if isResolvedID(resolved, thr.ThreadID) {
			continue
		}
		seen[thr.Path+"|"+thr.RuleKey] = true
	}
	newCount := 0
	for _, pub := range published {
		key := pub.Path + "|" + pub.RuleKey
		if !seen[key] {
			seen[key] = true
			newCount++
		}
	}
	for _, note := range notes {
		key := note.Path + "|" + note.RuleKey
		if !seen[key] {
			seen[key] = true
			newCount++
		}
	}
	return resolved, remaining + newCount
}

func isResolvedID(resolved []ResolvedThread, threadID string) bool {
	for _, entry := range resolved {
		if entry.ThreadID == threadID {
			return true
		}
	}
	return false
}

func computeGate(published []PublishedFinding, notes []FileSummaryNote, corroborated int) (string, string) {
	p0Count := 0
	p1Count := 0
	for _, pub := range published {
		if pub.Severity == "P0" {
			p0Count++
		}
		if pub.Severity == "P1" {
			p1Count++
		}
	}
	for _, note := range notes {
		if note.Severity == "P0" {
			p0Count++
		}
		if note.Severity == "P1" {
			p1Count++
		}
	}
	blocking := p0Count + p1Count
	if blocking > 0 {
		return "block", fmt.Sprintf("%d blocking findings (%d P0, %d P1); %d corroborated by 2+ independent passes", blocking, p0Count, p1Count, corroborated)
	}
	if len(published)+len(notes) == 0 {
		return "pass", "0 blocking or advisory findings; all reviewed hunks clear gate"
	}
	return "pass", fmt.Sprintf("0 blocking findings (%d advisory P2); cleared merge gate", len(published)+len(notes))
}

func buildWalkthrough(
	parsed ParsedDiff,
	delta DeltaPlan,
	published []PublishedFinding,
	notes []FileSummaryNote,
	resolved []ResolvedThread,
) []string {
	bullets := make([]string, 0, 8)
	for _, file := range parsed.Files {
		if len(bullets) >= 5 {
			break
		}
		hunkCount := len(file.Hunks)
		bullets = append(bullets, fmt.Sprintf("Updated `%s` across %d hunk(s).", file.Path, hunkCount))
	}
	if delta.SkippedUnchangedHunks > 0 {
		bullets = append(bullets, fmt.Sprintf("Incremental delta skipped %d unchanged hunk(s) (%d tokens saved).", delta.SkippedUnchangedHunks, delta.TokensSavedByDelta))
	}
	if len(resolved) > 0 {
		bullets = append(bullets, fmt.Sprintf("Auto-resolved %d fixed review thread(s) from earlier commits.", len(resolved)))
	}
	if len(published)+len(notes) > 0 {
		bullets = append(bullets, fmt.Sprintf("Published %d inline finding(s) and %d file-level summary note(s).", len(published), len(notes)))
	}
	if len(bullets) > 8 {
		return bullets[:8]
	}
	return bullets
}

func buildMermaid(repo string, parsed ParsedDiff, published []PublishedFinding, notes []FileSummaryNote) string {
	var builder strings.Builder
	builder.WriteString("flowchart LR\n")
	rootLabel := sanitizeMermaidLabel(repo)
	if rootLabel == "" {
		rootLabel = "Pull Request"
	}
	fmt.Fprintf(&builder, "  PR[\"%s\"]\n", rootLabel)
	limit := min(len(parsed.Files), 5)
	for idx := range limit {
		file := parsed.Files[idx]
		nodeID := fmt.Sprintf("F%d", idx+1)
		status := fileMermaidBadge(file.Path, published, notes)
		label := sanitizeMermaidLabel(file.Path + status)
		fmt.Fprintf(&builder, "  PR --> %s[\"%s\"]\n", nodeID, label)
	}
	return strings.TrimSuffix(builder.String(), "\n")
}

func fileMermaidBadge(path string, published []PublishedFinding, notes []FileSummaryNote) string {
	count := 0
	topSev := ""
	for _, pub := range published {
		if pub.Path == path {
			count++
			if topSev == "" || severityRank(pub.Severity) < severityRank(topSev) {
				topSev = pub.Severity
			}
		}
	}
	for _, note := range notes {
		if note.Path == path {
			count++
			if topSev == "" || severityRank(note.Severity) < severityRank(topSev) {
				topSev = note.Severity
			}
		}
	}
	if count == 0 {
		return " (clean)"
	}
	return fmt.Sprintf(" (%s x%d)", topSev, count)
}

func sanitizeMermaidLabel(raw string) string {
	cleaned := strings.ReplaceAll(raw, `"`, "'")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	return strings.TrimSpace(cleaned)
}

func buildGitHubPayload(
	gate string,
	gateReason string,
	walkthrough []string,
	mermaid string,
	published []PublishedFinding,
	notes []FileSummaryNote,
	resolved []ResolvedThread,
) GitHubReviewPayload {
	event := "COMMENT"
	if gate == "block" {
		event = "REQUEST_CHANGES"
	}
	var body strings.Builder
	body.WriteString("## Reaper PR Review\n\n")
	fmt.Fprintf(&body, "**Gate:** `%s` — %s\n\n", gate, gateReason)
	body.WriteString("### Walkthrough\n")
	for _, item := range walkthrough {
		fmt.Fprintf(&body, "- %s\n", item)
	}
	body.WriteString("\n```mermaid\n")
	body.WriteString(mermaid)
	body.WriteString("\n```\n")
	if len(notes) > 0 {
		body.WriteString("\n### File-Level Notes (Outside Hunk Bounds)\n")
		for _, note := range notes {
			fmt.Fprintf(&body, "- **[%s · %s:%d]** %s — %s\n", note.Severity, note.Path, note.OriginalLine, note.Title, note.Body)
		}
	}
	if len(resolved) > 0 {
		body.WriteString("\n### Auto-Resolved Threads\n")
		for _, thr := range resolved {
			fmt.Fprintf(&body, "- Resolved `%s` at `%s:%d` (%s)\n", thr.ThreadID, thr.Path, thr.Line, thr.Title)
		}
	}

	comments := make([]GitHubReviewComment, 0, len(published))
	for _, pub := range published {
		if !pub.InHunk || isCachedCarryover(pub) {
			continue
		}
		comment := GitHubReviewComment{
			Path: pub.Path,
			Side: pub.Side,
			Line: pub.Line,
			Body: formatCommentBody(pub),
		}
		if pub.StartLine > 0 && pub.StartLine < pub.Line {
			comment.StartLine = pub.StartLine
		}
		comments = append(comments, comment)
	}
	return GitHubReviewPayload{
		Event:    event,
		Body:     body.String(),
		Comments: comments,
	}
}

func appendCarriedSkippedThreads(
	parsed ParsedDiff,
	delta DeltaPlan,
	openThreads []ThreadRecord,
	minSev string,
	published []PublishedFinding,
) []PublishedFinding {
	floorRank := severityRank(minSev)
	for _, thr := range openThreads {
		if thr.Status != "open" || severityRank(thr.Severity) > floorRank {
			continue
		}
		line, inSkipped := FindSkippedHunkLine(delta.Files, thr)
		if !inSkipped {
			continue
		}
		side := normalizeSide(thr.Side)
		coord := ResolveCoordinate(parsed, thr.Path, side, line, line)
		if !coord.InHunk {
			continue
		}
		published = append(published, PublishedFinding{
			ID:             thr.ThreadID,
			Severity:       normalizeSeverity(thr.Severity),
			Category:       thr.Category,
			RuleKey:        thr.RuleKey,
			Title:          thr.Title,
			Body:           "Open thread retained from earlier commit because this hunk was unchanged (0 re-review tokens spent).",
			Path:           coord.Path,
			Side:           coord.Side,
			StartLine:      coord.StartLine,
			Line:           coord.Line,
			InHunk:         true,
			Sources:        []string{"sqlite:hunk-cache"},
			AgreementCount: 1,
		})
	}
	return published
}

func isCachedCarryover(pub PublishedFinding) bool {
	return len(pub.Sources) == 1 && pub.Sources[0] == "sqlite:hunk-cache"
}

func formatCommentBody(pub PublishedFinding) string {
	badge := pub.Severity
	if pub.AgreementCount >= 2 {
		badge = fmt.Sprintf("%s · Corroborated %dx", pub.Severity, pub.AgreementCount)
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "**[%s]** %s\n\n%s", badge, pub.Title, pub.Body)
	if pub.SuggestionVerified && pub.Suggestion != "" {
		builder.WriteString("\n\n```suggestion\n")
		builder.WriteString(pub.Suggestion)
		builder.WriteString("\n```")
	}
	return builder.String()
}

func buildCostReceipt(tokensUsed, tokensSaved int) CostReceipt {
	estimated := math.Round(float64(tokensUsed)*0.000003*10000) / 10000
	return CostReceipt{
		TokensUsed:          tokensUsed,
		TokensSavedByDelta:  tokensSaved,
		EstimatedRunCostUSD: estimated,
		SaasSeatMonthlyUSD:  24,
		DefaultTeamSeats:    25,
	}
}
