package review

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestVerifyWebhookSignatureAndCommand(t *testing.T) {
	secret := "test-webhook-secret"
	payload := []byte(`{"action":"opened"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	validSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifyWebhookSignature(secret, payload, validSig) {
		t.Fatalf("expected valid HMAC signature to verify")
	}
	if VerifyWebhookSignature(secret, []byte(`{"action":"closed"}`), validSig) {
		t.Fatalf("expected tampered payload to fail HMAC verification")
	}
	if VerifyWebhookSignature(secret, payload, "") {
		t.Fatalf("expected empty signature to fail")
	}
	if VerifyWebhookSignature("", payload, validSig) {
		t.Fatalf("expected empty secret to fail")
	}
	if !HasReviewCommand("Please run /reaper review on this PR") {
		t.Fatalf("expected /reaper review command to match")
	}
	if HasReviewCommand("LGTM ship it") {
		t.Fatalf("did not expect plain comment to match review command")
	}
}
