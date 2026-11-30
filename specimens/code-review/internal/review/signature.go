package review

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// VerifyWebhookSignature validates GitHub's X-Hub-Signature-256 header in constant time.
func VerifyWebhookSignature(secret string, payload []byte, signatureHeader string) bool {
	if secret == "" {
		return false
	}
	if !strings.HasPrefix(signatureHeader, "sha256=") {
		return false
	}
	hexSig := strings.TrimPrefix(signatureHeader, "sha256=")
	provided, err := hex.DecodeString(hexSig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	expected := mac.Sum(nil)
	return hmac.Equal(provided, expected)
}

// HasReviewCommand reports whether an issue comment body requests a PR review.
func HasReviewCommand(commentBody string) bool {
	return strings.Contains(strings.ToLower(commentBody), "/reaper review")
}
