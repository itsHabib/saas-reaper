package review

// DeltaPlan summarizes which hunks are skipped because their canonical digest matches a prior review.
type DeltaPlan struct {
	Files                 []DiffFile      `json:"files"`
	SkippedDigests        map[string]bool `json:"skippedDigests"`
	TotalHunks            int             `json:"totalHunks"`
	ReviewedHunks         int             `json:"reviewedHunks"`
	SkippedUnchangedHunks int             `json:"skippedUnchangedHunks"`
	TokensSavedByDelta    int             `json:"tokensSavedByDelta"`
	ReviewedPaths         map[string]bool `json:"reviewedPaths"`
}

// PlanDelta marks unchanged hunks in parsed using priorDigests unless forceFull is true.
func PlanDelta(parsed ParsedDiff, priorDigests map[string]bool, forceFull bool) DeltaPlan {
	plan := DeltaPlan{
		Files:          make([]DiffFile, len(parsed.Files)),
		SkippedDigests: make(map[string]bool),
		ReviewedPaths:  make(map[string]bool),
	}
	for fileIdx, file := range parsed.Files {
		copiedFile := DiffFile{
			Path:    file.Path,
			OldPath: file.OldPath,
			Hunks:   make([]DiffHunk, len(file.Hunks)),
		}
		for hunkIdx, hunk := range file.Hunks {
			plan.TotalHunks++
			copiedHunk := hunk
			if !forceFull && priorDigests[hunk.Digest] {
				copiedHunk.SkippedUnchanged = true
				plan.SkippedDigests[hunk.Digest] = true
				plan.SkippedUnchangedHunks++
				plan.TokensSavedByDelta += estimateHunkTokens(hunk)
				copiedFile.Hunks[hunkIdx] = copiedHunk
				continue
			}
			copiedHunk.SkippedUnchanged = false
			plan.ReviewedHunks++
			plan.ReviewedPaths[file.Path] = true
			copiedFile.Hunks[hunkIdx] = copiedHunk
		}
		plan.Files[fileIdx] = copiedFile
	}
	return plan
}

func estimateHunkTokens(hunk DiffHunk) int {
	return 120 + len(hunk.Lines)*18
}

// ResolveFixedThreads identifies previously open threads on files updated in this commit whose
// defect no longer reproduces in Stage 0 or Stage 1 results, while retaining open threads whose
// hunk was skipped unchanged.
func ResolveFixedThreads(
	plan DeltaPlan,
	openThreads []ThreadRecord,
	published []PublishedFinding,
	summaryNotes []FileSummaryNote,
	headSHA string,
) ([]ResolvedThread, int) {
	resolved := []ResolvedThread{}
	remainingOpen := 0
	for _, thr := range openThreads {
		if thr.Status != "open" {
			continue
		}
		if _, inSkipped := FindSkippedHunkLine(plan.Files, thr); inSkipped {
			remainingOpen++
			continue
		}
		if !plan.ReviewedPaths[thr.Path] {
			remainingOpen++
			continue
		}
		if threadDefectStillPresent(thr, published, summaryNotes) {
			remainingOpen++
			continue
		}
		resolved = append(resolved, ResolvedThread{
			ThreadID:      thr.ThreadID,
			Path:          thr.Path,
			Line:          thr.Line,
			Title:         thr.Title,
			ResolvedBySHA: headSHA,
		})
	}
	return resolved, remainingOpen
}

// FindSkippedHunkLine checks whether thr belongs to an unchanged skipped hunk in files and returns
// its current right/left line coordinate if so.
func FindSkippedHunkLine(files []DiffFile, thr ThreadRecord) (int, bool) {
	for _, file := range files {
		if file.Path != thr.Path {
			continue
		}
		if line, ok := matchLineInSkippedHunks(file.Hunks, thr); ok {
			return line, true
		}
	}
	return 0, false
}

func matchLineInSkippedHunks(hunks []DiffHunk, thr ThreadRecord) (int, bool) {
	for _, hunk := range hunks {
		if !hunk.SkippedUnchanged {
			continue
		}
		if hunkContainsThreadLine(hunk, thr) {
			return thr.Line, true
		}
		if line, ok := matchGuardRuleInHunk(thr.Path, hunk, thr.RuleKey); ok {
			return line, true
		}
	}
	return 0, false
}

func hunkContainsThreadLine(hunk DiffHunk, thr ThreadRecord) bool {
	for _, dl := range hunk.Lines {
		if thr.Side == "LEFT" && dl.OldLine == thr.Line && thr.Line > 0 {
			return true
		}
		if thr.Side != "LEFT" && dl.NewLine == thr.Line && thr.Line > 0 {
			return true
		}
	}
	return false
}

func matchGuardRuleInHunk(path string, hunk DiffHunk, ruleKey string) (int, bool) {
	if ruleKey == "" {
		return 0, false
	}
	for _, cand := range scanHunkGuards(path, hunk) {
		if cand.RuleKey == ruleKey {
			return cand.Line, true
		}
	}
	return 0, false
}

func threadDefectStillPresent(thr ThreadRecord, published []PublishedFinding, summaryNotes []FileSummaryNote) bool {
	for _, pub := range published {
		if pub.Path != thr.Path {
			continue
		}
		if thr.RuleKey != "" && pub.RuleKey == thr.RuleKey {
			return true
		}
		if thr.RuleKey == "" && pub.Title == thr.Title {
			return true
		}
	}
	for _, note := range summaryNotes {
		if note.Path != thr.Path {
			continue
		}
		if thr.RuleKey != "" && note.RuleKey == thr.RuleKey {
			return true
		}
		if thr.RuleKey == "" && note.Title == thr.Title {
			return true
		}
	}
	return false
}
