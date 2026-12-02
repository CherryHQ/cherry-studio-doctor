package redact

import (
	"strings"
	"testing"
)

func TestRedactsKnownValuesAndPatterns(t *testing.T) {
	secrets := New()
	secrets.Add("super-secret-key-value")
	secrets.Add("short")
	input := "key=super-secret-key-value token=sk-abcdefghijklmnopqrstuvwxyz and AIzaSyABCDEFGHIJKLMNOPQRSTUV"
	output := secrets.Redact(input)
	if strings.Contains(output, "super-secret-key-value") {
		t.Fatalf("known secret survived: %s", output)
	}
	if strings.Contains(output, "sk-abcdefghijklmnopqrstuvwxyz") || strings.Contains(output, "AIzaSyABCDEFGHIJKLMNOPQRSTUV") {
		t.Fatalf("pattern secret survived: %s", output)
	}
	if !strings.Contains(output, "<redacted>") {
		t.Fatalf("expected redaction marker: %s", output)
	}
	if !secrets.Contains(input) {
		t.Fatal("Contains should detect a secret")
	}
	if secrets.Contains("nothing to see") {
		t.Fatal("Contains produced a false positive")
	}
}

func TestRedactsKeyEchoFromProviderErrors(t *testing.T) {
	output := Sanitize(`HTTP 401: {"error":{"message":"invalid key: AcF5Cb (tid: 42)"}}`)
	if strings.Contains(output, "AcF5Cb") {
		t.Fatalf("key fragment survived: %s", output)
	}
	if !strings.Contains(output, "invalid key: <redacted>") {
		t.Fatalf("expected key label to be preserved: %s", output)
	}
}

func TestShortValuesAreNotTracked(t *testing.T) {
	secrets := New()
	secrets.Add("short")
	if secrets.Contains("short") {
		t.Fatal("values shorter than 8 characters must not be treated as secrets")
	}
}
