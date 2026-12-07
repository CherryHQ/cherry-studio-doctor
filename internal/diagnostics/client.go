package diagnostics

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultEndpoint    = "https://api.cherry-ai.com/diagnostics"
	clientID           = "cherry-studio"
	clientSecretSuffix = "GvI6I5ZrEHcGOWjO5AKhJKGmnwwGfM62XKpWqkjhvzRU2NZIinM77aTGIqhqys0g"
	maxResponseBytes   = 64 << 10
	defaultTimeout     = 2 * time.Minute
)

// clientSecret is injected by the release build with
// -X github.com/CherryHQ/cherry-studio-doctor/internal/diagnostics.clientSecret.
// An empty value disables upload without affecting the rest of Doctor.
var clientSecret string

// clientEndpoint is a build-time override used only by local end-to-end tests.
// Release builds leave it empty and use DefaultEndpoint.
var clientEndpoint string

const (
	KindInvalidArchive     = "invalid_archive"
	KindAuthentication     = "authentication_failed"
	KindArchiveTooLarge    = "archive_too_large"
	KindRateLimited        = "rate_limited"
	KindServiceUnavailable = "service_unavailable"
	KindRejected           = "submission_rejected"
	KindUnknown            = "submission_unknown"
)

type Client struct {
	Endpoint string
	Secret   string
	HTTP     *http.Client
}

type Result struct {
	ReportID    string `json:"reportId"`
	ReportURL   string `json:"reportUrl"`
	Status      string `json:"status,omitempty"`
	SubmittedAt string `json:"submittedAt,omitempty"`
}

type Error struct {
	Kind   string
	Detail string
	Status int
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return e.Detail
	}
	return e.Kind
}

func DefaultClient() *Client {
	secret := ""
	if clientSecret != "" {
		secret = clientSecret + "." + clientSecretSuffix
	}
	endpoint := DefaultEndpoint
	if clientEndpoint != "" {
		endpoint = clientEndpoint
	}
	return &Client{
		Endpoint: endpoint,
		Secret:   secret,
		HTTP:     &http.Client{Timeout: defaultTimeout},
	}
}

func NewClient(endpoint, secret string) *Client {
	return &Client{Endpoint: endpoint, Secret: secret, HTTP: &http.Client{Timeout: defaultTimeout}}
}

func (c *Client) Configured() bool {
	return c != nil && c.Endpoint != "" && c.Secret != ""
}

func (c *Client) Upload(ctx context.Context, data []byte, fileName, description string) (Result, error) {
	if !c.Configured() {
		return Result{}, &Error{Kind: KindAuthentication, Detail: "diagnostics upload is not configured in this build"}
	}
	if len(data) == 0 {
		return Result{}, &Error{Kind: KindInvalidArchive, Detail: "the diagnostics bundle is empty"}
	}
	if len(data) > maxBundleBytes {
		return Result{}, &Error{Kind: KindArchiveTooLarge, Detail: "the diagnostics bundle is too large"}
	}

	description = normalizeDescription(description)
	fileDigest := sha256.Sum256(data)
	fileSHA := hex.EncodeToString(fileDigest[:])
	requestID, err := newUUID()
	if err != nil {
		return Result{}, err
	}
	headers := UploadHeaders(c.Secret, time.Now().Unix(), requestID, int64(len(data)), fileSHA, description)

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("description", description); err != nil {
		return Result{}, err
	}
	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, escapeQuotes(fileName)))
	partHeader.Set("Content-Type", "application/zip")
	part, err := form.CreatePart(partHeader)
	if err != nil {
		return Result{}, err
	}
	if _, err := part.Write(data); err != nil {
		return Result{}, err
	}
	if err := form.Close(); err != nil {
		return Result{}, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, &body)
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.Header.Set("Accept", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultTimeout}
	}
	response, err := httpClient.Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Result{}, &Error{Kind: KindUnknown, Detail: "the upload did not finish; it may have reached the server"}
		}
		return Result{}, &Error{Kind: KindUnknown, Detail: "the upload did not finish; it may have reached the server"}
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Result{}, rejected(response.StatusCode, payload)
	}
	return uploaded(c.Endpoint, payload)
}

// UploadHeaders builds the v2 signature headers. The string order and the
// normalized description must match the app's diagnostic upload client.
func UploadHeaders(secret string, timestamp int64, requestID string, fileSize int64, fileSHA, description string) map[string]string {
	normalizedSHA := strings.ToLower(fileSHA)
	descriptionDigest := sha256.Sum256([]byte(description))
	descriptionSHA := hex.EncodeToString(descriptionDigest[:])
	parts := []string{
		"v2",
		http.MethodPost,
		"/diagnostics",
		"",
		clientID,
		fmt.Sprintf("%d", timestamp),
		requestID,
		fmt.Sprintf("%d", fileSize),
		normalizedSHA,
		descriptionSHA,
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strings.Join(parts, "\n")))
	return map[string]string{
		"X-Signature-Version":  "2",
		"X-Client-ID":          clientID,
		"X-Timestamp":          fmt.Sprintf("%d", timestamp),
		"X-Request-ID":         requestID,
		"X-File-Size":          fmt.Sprintf("%d", fileSize),
		"X-File-SHA256":        normalizedSHA,
		"X-Description-SHA256": descriptionSHA,
		"X-Signature":          hex.EncodeToString(mac.Sum(nil)),
	}
}

func uploaded(endpoint string, payload []byte) (Result, error) {
	var value struct {
		ID        string `json:"id"`
		Status    string `json:"status"`
		CreatedAt string `json:"created_at"`
	}
	if err := json.Unmarshal(payload, &value); err != nil || strings.TrimSpace(value.ID) == "" {
		return Result{}, &Error{Kind: KindUnknown, Detail: "the server accepted the upload but returned no report id"}
	}
	return Result{
		ReportID:    value.ID,
		ReportURL:   strings.TrimRight(endpoint, "/") + "/" + url.PathEscape(value.ID),
		Status:      value.Status,
		SubmittedAt: value.CreatedAt,
	}, nil
}

func rejected(status int, payload []byte) error {
	if status == http.StatusBadRequest {
		var value struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(payload, &value) == nil && value.Code == "invalid_diagnostic_archive" {
			return &Error{Kind: KindInvalidArchive, Detail: "the server could not read this diagnostics bundle", Status: status}
		}
		return &Error{Kind: KindRejected, Detail: fmt.Sprintf("the server rejected the upload (HTTP %d)", status), Status: status}
	}
	detail := fmt.Sprintf("the server rejected the upload (HTTP %d)", status)
	switch status {
	case http.StatusUnauthorized, http.StatusConflict:
		return &Error{Kind: KindAuthentication, Detail: "the server rejected this build's upload credentials", Status: status}
	case http.StatusRequestEntityTooLarge:
		return &Error{Kind: KindArchiveTooLarge, Detail: "the diagnostics bundle is too large for the server", Status: status}
	case http.StatusTooManyRequests:
		return &Error{Kind: KindRateLimited, Detail: "the server is rate limiting uploads; try again later", Status: status}
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return &Error{Kind: KindServiceUnavailable, Detail: "the diagnostics service is unavailable; try again later", Status: status}
	}
	return &Error{Kind: KindRejected, Detail: detail, Status: status}
}

func normalizeDescription(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	return strings.ReplaceAll(value, "\n", "\r\n")
}

func escapeQuotes(value string) string {
	return strings.NewReplacer("\\", "\\\\", `"`, "\\\"").Replace(value)
}

func newUUID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}
