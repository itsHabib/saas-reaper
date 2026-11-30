package review

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// DiffLineKind identifies whether a unified diff line is context, added, or deleted.
type DiffLineKind string

// Supported unified diff line kinds.
const (
	LineContext DiffLineKind = "context"
	LineAdd     DiffLineKind = "add"
	LineDel     DiffLineKind = "del"
)

// ParsedDiff contains all files parsed from a unified diff patch.
type ParsedDiff struct {
	Files []DiffFile `json:"files"`
}

// DiffFile groups all unified diff hunks belonging to a single repository file path.
type DiffFile struct {
	Path    string     `json:"path"`
	OldPath string     `json:"oldPath,omitempty"`
	Hunks   []DiffHunk `json:"hunks"`
}

// DiffHunk represents a single @@ ... @@ unified diff hunk with canonical SHA-256 digest.
type DiffHunk struct {
	Header           string     `json:"header"`
	OldStart         int        `json:"oldStart"`
	OldCount         int        `json:"oldCount"`
	NewStart         int        `json:"newStart"`
	NewCount         int        `json:"newCount"`
	Digest           string     `json:"digest"`
	SkippedUnchanged bool       `json:"skippedUnchanged"`
	Lines            []DiffLine `json:"lines"`
}

// DiffLine holds a single line inside a unified diff hunk with exact old and new line numbers.
type DiffLine struct {
	Kind    DiffLineKind `json:"kind"`
	OldLine int          `json:"oldLine"`
	NewLine int          `json:"newLine"`
	Content string       `json:"content"`
}

// ResolvedCoordinate records whether a candidate coordinate resolves inside a single diff hunk.
type ResolvedCoordinate struct {
	Path      string `json:"path"`
	Side      string `json:"side"`
	StartLine int    `json:"startLine"`
	Line      int    `json:"line"`
	InHunk    bool   `json:"inHunk"`
	HunkIndex int    `json:"hunkIndex"`
	Clamped   bool   `json:"clamped"`
}

type diffParser struct {
	files   []DiffFile
	curFile *DiffFile
	curHunk *DiffHunk
	oldLine int
	newLine int
}

// ParseDiff parses a multi-file unified diff into structured files, hunks, lines, and digests.
func ParseDiff(raw string) (ParsedDiff, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ParsedDiff{}, fmt.Errorf("%w: empty diff", ErrInvalidDiff)
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	parser := diffParser{files: []DiffFile{}}
	for _, rawLine := range lines {
		if err := parser.consume(rawLine); err != nil {
			return ParsedDiff{}, err
		}
	}
	parser.flushHunk()
	parser.flushFile()
	if len(parser.files) == 0 {
		return ParsedDiff{}, fmt.Errorf("%w: no diff files found", ErrInvalidDiff)
	}
	return ParsedDiff{Files: parser.files}, nil
}

func (p *diffParser) consume(line string) error {
	if strings.HasPrefix(line, "diff --git ") {
		return p.startGitFile(line)
	}
	if strings.HasPrefix(line, "--- ") {
		return p.handleOldHeader(line)
	}
	if strings.HasPrefix(line, "+++ ") {
		return p.handleNewHeader(line)
	}
	if strings.HasPrefix(line, "rename from ") {
		p.ensureFile()
		p.curFile.OldPath = strings.TrimSpace(strings.TrimPrefix(line, "rename from "))
		return nil
	}
	if strings.HasPrefix(line, "rename to ") {
		p.ensureFile()
		p.curFile.Path = strings.TrimSpace(strings.TrimPrefix(line, "rename to "))
		return nil
	}
	if strings.HasPrefix(line, "@@ ") {
		return p.startHunk(line)
	}
	if p.curHunk == nil {
		return nil
	}
	if strings.HasPrefix(line, `\ No newline at end of file`) {
		return nil
	}
	return p.consumeHunkLine(line)
}

func (p *diffParser) startGitFile(line string) error {
	p.flushHunk()
	p.flushFile()
	rest := strings.TrimPrefix(line, "diff --git ")
	parts := strings.Fields(rest)
	oldPath := ""
	newPath := ""
	if len(parts) >= 2 {
		oldPath = normalizeDiffPath(parts[0])
		newPath = normalizeDiffPath(parts[1])
	}
	p.curFile = &DiffFile{
		Path:    newPath,
		OldPath: oldPath,
		Hunks:   []DiffHunk{},
	}
	return nil
}

func (p *diffParser) handleOldHeader(line string) error {
	if p.curHunk != nil {
		return p.consumeHunkLine(line)
	}
	p.ensureFile()
	path := normalizeDiffPath(strings.TrimSpace(strings.TrimPrefix(line, "--- ")))
	if path != "" && path != "/dev/null" {
		p.curFile.OldPath = path
	}
	return nil
}

func (p *diffParser) handleNewHeader(line string) error {
	if p.curHunk != nil {
		return p.consumeHunkLine(line)
	}
	p.ensureFile()
	path := normalizeDiffPath(strings.TrimSpace(strings.TrimPrefix(line, "+++ ")))
	if path != "" && path != "/dev/null" {
		p.curFile.Path = path
	}
	if p.curFile.Path == "" && p.curFile.OldPath != "" {
		p.curFile.Path = p.curFile.OldPath
	}
	return nil
}

func (p *diffParser) startHunk(line string) error {
	p.flushHunk()
	p.ensureFile()
	oldStart, oldCount, newStart, newCount, err := parseHunkHeader(line)
	if err != nil {
		return err
	}
	p.oldLine = oldStart
	p.newLine = newStart
	p.curHunk = &DiffHunk{
		Header:   line,
		OldStart: oldStart,
		OldCount: oldCount,
		NewStart: newStart,
		NewCount: newCount,
		Lines:    []DiffLine{},
	}
	return nil
}

func (p *diffParser) consumeHunkLine(line string) error {
	if line == "" {
		// Trailing empty line at EOF outside hunk body when hunk is already complete.
		if p.hunkComplete() {
			p.flushHunk()
			return nil
		}
		p.appendContext("")
		return nil
	}
	prefix := line[0]
	content := line[1:]
	switch prefix {
	case ' ':
		p.appendContext(content)
	case '+':
		p.curHunk.Lines = append(p.curHunk.Lines, DiffLine{
			Kind:    LineAdd,
			OldLine: 0,
			NewLine: p.newLine,
			Content: content,
		})
		p.newLine++
	case '-':
		p.curHunk.Lines = append(p.curHunk.Lines, DiffLine{
			Kind:    LineDel,
			OldLine: p.oldLine,
			NewLine: 0,
			Content: content,
		})
		p.oldLine++
	default:
		return fmt.Errorf("%w: unexpected hunk line prefix %q", ErrInvalidDiff, string(prefix))
	}
	return nil
}

func (p *diffParser) appendContext(content string) {
	p.curHunk.Lines = append(p.curHunk.Lines, DiffLine{
		Kind:    LineContext,
		OldLine: p.oldLine,
		NewLine: p.newLine,
		Content: content,
	})
	p.oldLine++
	p.newLine++
}

func (p *diffParser) hunkComplete() bool {
	if p.curHunk == nil {
		return true
	}
	oldSeen := 0
	newSeen := 0
	for _, entry := range p.curHunk.Lines {
		if entry.Kind == LineContext || entry.Kind == LineDel {
			oldSeen++
		}
		if entry.Kind == LineContext || entry.Kind == LineAdd {
			newSeen++
		}
	}
	return oldSeen >= p.curHunk.OldCount && newSeen >= p.curHunk.NewCount
}

func (p *diffParser) ensureFile() {
	if p.curFile != nil {
		return
	}
	p.curFile = &DiffFile{Hunks: []DiffHunk{}}
}

func (p *diffParser) flushHunk() {
	if p.curHunk == nil {
		return
	}
	p.curHunk.Digest = computeHunkDigest(p.curHunk.Lines)
	p.ensureFile()
	p.curFile.Hunks = append(p.curFile.Hunks, *p.curHunk)
	p.curHunk = nil
}

func (p *diffParser) flushFile() {
	if p.curFile == nil {
		return
	}
	if p.curFile.Path == "" {
		p.curFile.Path = p.curFile.OldPath
	}
	if p.curFile.Path != "" || len(p.curFile.Hunks) > 0 {
		p.files = append(p.files, *p.curFile)
	}
	p.curFile = nil
}

func computeHunkDigest(lines []DiffLine) string {
	hasher := sha256.New()
	for _, entry := range lines {
		_, _ = fmt.Fprintf(hasher, "%s:%s\n", entry.Kind, entry.Content)
	}
	return "sha256:" + hex.EncodeToString(hasher.Sum(nil))
}

func parseHunkHeader(header string) (int, int, int, int, error) {
	endIdx := strings.Index(header[3:], " @@")
	if endIdx < 0 {
		return 0, 0, 0, 0, fmt.Errorf("%w: malformed hunk header %q", ErrInvalidDiff, header)
	}
	rangeText := strings.TrimSpace(header[3 : 3+endIdx])
	parts := strings.Fields(rangeText)
	if len(parts) < 2 {
		return 0, 0, 0, 0, fmt.Errorf("%w: missing hunk ranges in %q", ErrInvalidDiff, header)
	}
	oldStart, oldCount, err := parseRangeToken(parts[0], "-")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	newStart, newCount, err := parseRangeToken(parts[1], "+")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	return oldStart, oldCount, newStart, newCount, nil
}

func parseRangeToken(token, prefix string) (int, int, error) {
	if !strings.HasPrefix(token, prefix) {
		return 0, 0, fmt.Errorf("%w: expected prefix %s in %q", ErrInvalidDiff, prefix, token)
	}
	body := strings.TrimPrefix(token, prefix)
	startStr, countStr, hasComma := strings.Cut(body, ",")
	start, err := strconv.Atoi(startStr)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: invalid start line in %q", ErrInvalidDiff, token)
	}
	if !hasComma {
		return start, 1, nil
	}
	count, err := strconv.Atoi(countStr)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: invalid line count in %q", ErrInvalidDiff, token)
	}
	return start, count, nil
}

func normalizeDiffPath(raw string) string {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "a/")
	cleaned = strings.TrimPrefix(cleaned, "b/")
	return cleaned
}

// ResolveCoordinate checks whether (path, side, startLine, line) falls inside an actual diff hunk
// and clamps cross-hunk multi-line start lines to stay within the containing hunk.
func ResolveCoordinate(parsed ParsedDiff, path, side string, startLine, line int) ResolvedCoordinate {
	normPath := normalizeDiffPath(path)
	normSide := normalizeSide(side)
	result := ResolvedCoordinate{
		Path: normPath,
		Side: normSide,
		Line: line,
	}
	file, ok := findDiffFile(parsed.Files, normPath)
	if !ok || line <= 0 {
		return result
	}
	hunkIdx, minValid, found := findContainingHunk(file.Hunks, normSide, line)
	if !found {
		return result
	}
	resolvedStart, clamped := clampStartLine(file.Hunks[hunkIdx], normSide, startLine, line, minValid)
	result.InHunk = true
	result.HunkIndex = hunkIdx
	result.StartLine = resolvedStart
	result.Clamped = clamped
	return result
}

func normalizeSide(side string) string {
	if strings.EqualFold(strings.TrimSpace(side), "LEFT") {
		return "LEFT"
	}
	return "RIGHT"
}

func findDiffFile(files []DiffFile, path string) (DiffFile, bool) {
	for _, entry := range files {
		if entry.Path == path || entry.OldPath == path {
			return entry, true
		}
	}
	return DiffFile{}, false
}

func findContainingHunk(hunks []DiffHunk, side string, line int) (int, int, bool) {
	for idx, hunk := range hunks {
		minLine, found := hunkBoundsForLine(hunk, side, line)
		if found {
			return idx, minLine, true
		}
	}
	return 0, 0, false
}

func hunkBoundsForLine(hunk DiffHunk, side string, target int) (int, bool) {
	minLine := 0
	found := false
	for _, entry := range hunk.Lines {
		num := lineNumberForSide(entry, side)
		if num <= 0 {
			continue
		}
		if minLine == 0 || num < minLine {
			minLine = num
		}
		if num == target {
			found = true
		}
	}
	return minLine, found
}

func lineNumberForSide(entry DiffLine, side string) int {
	if side == "LEFT" {
		if entry.Kind == LineDel || entry.Kind == LineContext {
			return entry.OldLine
		}
		return 0
	}
	if entry.Kind == LineAdd || entry.Kind == LineContext {
		return entry.NewLine
	}
	return 0
}

func clampStartLine(hunk DiffHunk, side string, startLine, line, minValid int) (int, bool) {
	if startLine <= 0 || startLine == line {
		return line, false
	}
	if startLine > line {
		return line, true
	}
	_, startFound := hunkBoundsForLine(hunk, side, startLine)
	if startFound {
		return startLine, false
	}
	if minValid > 0 && minValid <= line {
		return minValid, true
	}
	return line, true
}

// TargetLines extracts the source line contents for [startLine..line] on the given side.
func TargetLines(parsed ParsedDiff, path, side string, startLine, line int) []string {
	file, ok := findDiffFile(parsed.Files, normalizeDiffPath(path))
	if !ok {
		return nil
	}
	normSide := normalizeSide(side)
	if startLine <= 0 || startLine > line {
		startLine = line
	}
	out := []string{}
	for _, hunk := range file.Hunks {
		for _, entry := range hunk.Lines {
			num := lineNumberForSide(entry, normSide)
			if num >= startLine && num <= line {
				out = append(out, entry.Content)
			}
		}
	}
	return out
}
