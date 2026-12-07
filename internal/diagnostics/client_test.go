package diagnostics

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestUploadHeadersMatchV2Signature(t *testing.T) {
	description := "line one\r\nline two"
	fileSHA := strings.Repeat("a", 64)
	headers := UploadHeaders("base.secret", 1700000000, "123e4567-e89b-42d3-a456-426614174000", 1234, fileSHA, description)

	descriptionDigest := sha256.Sum256([]byte(description))
	signatureString := strings.Join([]string{
		"v2",
		"POST",
		"/diagnostics",
		"",
		"cherry-studio",
		"1700000000",
		"123e4567-e89b-42d3-a456-426614174000",
		"1234",
		fileSHA,
		hex.EncodeToString(descriptionDigest[:]),
	}, "\n")
	mac := hmac.New(sha256.New, []byte("base.secret"))
	mac.Write([]byte(signatureString))

	if headers["X-Signature"] != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("signature = %q", headers["X-Signature"])
	}
	if headers["X-Signature-Version"] != "2" || headers["X-Client-ID"] != "cherry-studio" {
		t.Fatalf("headers = %+v", headers)
	}
	if headers["X-Description-SHA256"] != hex.EncodeToString(descriptionDigest[:]) {
		t.Fatalf("description hash = %q", headers["X-Description-SHA256"])
	}
}

func TestUploadPostsSignedArchive(t *testing.T) {
	var received struct {
		description string
		file        []byte
		headers     http.Header
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if err := request.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse form: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		file, header, err := request.FormFile("file")
		if err != nil {
			t.Errorf("form file: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		received.description = request.FormValue("description")
		received.file = data
		received.headers = request.Header.Clone()
		if header.Filename == "" || header.Header.Get("Content-Type") != "application/zip" {
			t.Errorf("file part = %q %q", header.Filename, header.Header.Get("Content-Type"))
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]string{
			"id":         "report-123",
			"status":     "pending",
			"created_at": "2026-12-07T10:00:00Z",
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "base.secret")
	result, err := client.Upload(context.Background(), []byte("zip-bytes"), "bundle.zip", "first line\nsecond line")
	if err != nil {
		t.Fatal(err)
	}
	if result.ReportID != "report-123" || result.ReportURL != server.URL+"/report-123" {
		t.Fatalf("result = %+v", result)
	}
	if received.description != "first line\r\nsecond line" {
		t.Fatalf("description = %q", received.description)
	}
	if string(received.file) != "zip-bytes" {
		t.Fatalf("file = %q", received.file)
	}
	headers := received.headers
	if headers.Get("X-Signature-Version") != "2" || headers.Get("X-Client-ID") != "cherry-studio" {
		t.Fatalf("headers = %+v", headers)
	}
	if !uuidPattern.MatchString(headers.Get("X-Request-ID")) {
		t.Fatalf("request id = %q", headers.Get("X-Request-ID"))
	}
	digest := sha256.Sum256([]byte("zip-bytes"))
	if headers.Get("X-File-SHA256") != hex.EncodeToString(digest[:]) || headers.Get("X-File-Size") != "9" {
		t.Fatalf("file headers = %+v", headers)
	}
	descriptionDigest := sha256.Sum256([]byte(received.description))
	expected := strings.Join([]string{
		"v2",
		"POST",
		"/diagnostics",
		"",
		"cherry-studio",
		headers.Get("X-Timestamp"),
		headers.Get("X-Request-ID"),
		"9",
		hex.EncodeToString(digest[:]),
		hex.EncodeToString(descriptionDigest[:]),
	}, "\n")
	mac := hmac.New(sha256.New, []byte("base.secret"))
	mac.Write([]byte(expected))
	if headers.Get("X-Signature") != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("server-side signature check failed")
	}
}

func TestUploadMapsServerRejections(t *testing.T) {
	cases := []struct {
		status int
		body   string
		kind   string
	}{
		{http.StatusBadRequest, `{"code":"invalid_diagnostic_archive"}`, KindInvalidArchive},
		{http.StatusUnauthorized, `{}`, KindAuthentication},
		{http.StatusConflict, `{}`, KindAuthentication},
		{http.StatusRequestEntityTooLarge, `{}`, KindArchiveTooLarge},
		{http.StatusTooManyRequests, `{}`, KindRateLimited},
		{http.StatusBadGateway, `{}`, KindServiceUnavailable},
		{http.StatusInternalServerError, `{}`, KindRejected},
	}
	for _, testCase := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(testCase.status)
			_, _ = writer.Write([]byte(testCase.body))
		}))
		client := NewClient(server.URL, "secret")
		_, err := client.Upload(context.Background(), []byte("zip"), "bundle.zip", "description")
		server.Close()
		if err == nil {
			t.Fatalf("status %d: expected an error", testCase.status)
		}
		var uploadError *Error
		if !errors.As(err, &uploadError) || uploadError.Kind != testCase.kind {
			t.Fatalf("status %d: error = %+v", testCase.status, err)
		}
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("network down")
}

func TestUploadNetworkFailureIsUnknown(t *testing.T) {
	client := NewClient("http://example.invalid/diagnostics", "secret")
	client.HTTP = &http.Client{Transport: failingTransport{}}
	_, err := client.Upload(context.Background(), []byte("zip"), "bundle.zip", "description")
	var uploadError *Error
	if !errors.As(err, &uploadError) || uploadError.Kind != KindUnknown {
		t.Fatalf("error = %+v", err)
	}
}

func TestNormalizeDescription(t *testing.T) {
	if got := normalizeDescription("a\r\nb\rc\n"); got != "a\r\nb\r\nc\r\n" {
		t.Fatalf("normalized = %q", got)
	}
}
