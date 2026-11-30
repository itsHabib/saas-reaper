package review

import (
	"errors"
	"strings"
	"testing"
)

const sampleMultiFileDiff = `diff --git a/internal/orders/query.go b/internal/orders/query.go
index 1111111..2222222 100644
--- a/internal/orders/query.go
+++ b/internal/orders/query.go
@@ -10,4 +10,5 @@ func LookupOrder(ctx context.Context, db *sql.DB, id string) (string, error) {
 	if id == "" {
 		return "", errors.New("empty id")
 	}
+	q := fmt.Sprintf("SELECT state FROM orders WHERE id = '%s'", id)
 	return q, nil
@@ -40,3 +41,4 @@ func OtherFunc() string {
 	a := "ok"
+	b := "next"
 	return a + b
 }
diff --git a/internal/payments/newfile.go b/internal/payments/newfile.go
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/internal/payments/newfile.go
@@ -0,0 +1,3 @@
+package payments
+
+func Ping() string { return "ok" }
\ No newline at end of file
`

func TestParseDiffAndCoordinateResolution(t *testing.T) {
	parsed, err := ParseDiff(sampleMultiFileDiff)
	if err != nil {
		t.Fatalf("ParseDiff unexpected error: %v", err)
	}
	if len(parsed.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(parsed.Files))
	}
	if len(parsed.Files[0].Hunks) != 2 {
		t.Fatalf("expected 2 hunks in first file, got %d", len(parsed.Files[0].Hunks))
	}
	digest := parsed.Files[0].Hunks[0].Digest
	if !strings.HasPrefix(digest, "sha256:") || len(digest) != len("sha256:")+64 {
		t.Fatalf("unexpected hunk digest %q", digest)
	}

	inHunk := ResolveCoordinate(parsed, "b/internal/orders/query.go", "RIGHT", 13, 13)
	if !inHunk.InHunk || inHunk.StartLine != 13 || inHunk.Line != 13 || inHunk.Clamped {
		t.Fatalf("expected exact in-hunk match, got %+v", inHunk)
	}

	// Span crossing from hunk 0 (lines 10-14) into hunk 1 (new lines 41-44) must clamp startLine to hunk 1 start (41).
	crossHunk := ResolveCoordinate(parsed, "internal/orders/query.go", "RIGHT", 12, 42)
	if !crossHunk.InHunk || !crossHunk.Clamped || crossHunk.StartLine != 41 || crossHunk.Line != 42 {
		t.Fatalf("expected clamped startLine 41 inside hunk 1, got %+v", crossHunk)
	}

	// Out-of-hunk line must report InHunk=false so it never causes a 422 on GitHub.
	outOfHunk := ResolveCoordinate(parsed, "internal/orders/query.go", "RIGHT", 95, 95)
	if outOfHunk.InHunk {
		t.Fatalf("expected line 95 to be out of hunk, got %+v", outOfHunk)
	}
}

func TestParseDiffRejectsEmptyAndMalformed(t *testing.T) {
	if _, err := ParseDiff("   "); !errors.Is(err, ErrInvalidDiff) {
		t.Fatalf("expected ErrInvalidDiff for empty input, got %v", err)
	}
	bad := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ bad @@\n+x\n"
	if _, err := ParseDiff(bad); !errors.Is(err, ErrInvalidDiff) {
		t.Fatalf("expected ErrInvalidDiff for malformed hunk header, got %v", err)
	}
}
