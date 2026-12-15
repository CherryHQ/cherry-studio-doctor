package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
)

type Attempt struct {
	Label      string `json:"label"`
	ProviderID string `json:"providerId"`
	OK         bool   `json:"ok"`
	Reason     string `json:"reason,omitempty"`
	AuthFailed bool   `json:"authFailed,omitempty"`
}

type CheckOptions struct {
	Client   *http.Client
	Timeout  time.Duration
	Attempts int
}

type CheckResult struct {
	Candidate *model.Candidate `json:"candidate"`
	Attempts  []Attempt        `json:"attempts"`
}

func ChatEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(baseURL, "/")
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

const probeTool = "report_ready"

// The repair loop depends on tool calling, so the probe forces one tool call
// instead of accepting any text completion.
func BuildProbeBody(modelID string) []byte {
	return buildProbeBody(modelID, true)
}

func buildProbeBody(modelID string, forced bool) []byte {
	var choice any = "auto"
	if forced {
		choice = map[string]any{"type": "function", "function": map[string]any{"name": probeTool}}
	}
	body := map[string]any{
		"model": modelID,
		"messages": []map[string]any{{
			"role":    "user",
			"content": "Call the report_ready tool with ready=true. Do not reply in text.",
		}},
		"tools": []map[string]any{{
			"type": "function",
			"function": map[string]any{
				"name":        probeTool,
				"description": "Report that this model supports tool calling.",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{"ready": map[string]any{"type": "boolean"}},
					"required":   []string{"ready"},
				},
			},
		}},
		"tool_choice": choice,
		"temperature": 0,
		"max_tokens":  128,
		"stream":      false,
	}
	data, _ := json.Marshal(body)
	return data
}

func ValidateCandidate(ctx context.Context, candidate model.Candidate, options CheckOptions) Attempt {
	timeout := options.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	client := options.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	label := candidate.ProviderID + "::" + candidate.ModelID

	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	status, body, err := probe(requestCtx, client, candidate, true)
	if err != nil {
		return Attempt{Label: label, ProviderID: candidate.ProviderID, Reason: redact.Sanitize(err.Error())}
	}
	// Some OpenAI-compatible gateways reject a forced tool_choice even though
	// the agent itself only ever uses `auto`; retry the same probe with auto.
	if status == http.StatusBadRequest && mentionsToolChoice(body) {
		status, body, err = probe(requestCtx, client, candidate, false)
		if err != nil {
			return Attempt{Label: label, ProviderID: candidate.ProviderID, Reason: redact.Sanitize(err.Error())}
		}
	}

	if status < 200 || status >= 300 {
		reason := fmt.Sprintf("HTTP %d", status)
		if text := strings.TrimSpace(string(body)); text != "" {
			reason += ": " + truncate(text, 300)
		}
		return Attempt{
			Label:      label,
			ProviderID: candidate.ProviderID,
			Reason:     redact.Sanitize(reason),
			AuthFailed: status == 401 || status == 403,
		}
	}

	if name := toolCallName(body); name != "" {
		if name == probeTool {
			return Attempt{Label: label, ProviderID: candidate.ProviderID, OK: true}
		}
		return Attempt{Label: label, ProviderID: candidate.ProviderID, Reason: "model called unexpected tool " + name}
	}
	if strings.TrimSpace(extractText(body)) != "" {
		return Attempt{Label: label, ProviderID: candidate.ProviderID, Reason: "model replied in text instead of calling the probe tool"}
	}
	return Attempt{Label: label, ProviderID: candidate.ProviderID, Reason: "empty reply from model"}
}

func probe(ctx context.Context, client *http.Client, candidate model.Candidate, forced bool) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, ChatEndpoint(EndpointBase(candidate)), bytes.NewReader(buildProbeBody(candidate.ModelID, forced)))
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	if candidate.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+candidate.APIKey)
	}

	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return 0, nil, err
	}
	return response.StatusCode, body, nil
}

func mentionsToolChoice(body []byte) bool {
	lower := strings.ToLower(string(body))
	return strings.Contains(lower, "tool_choice") || strings.Contains(lower, "tool choice") || strings.Contains(lower, "tool-choice")
}

type chatPayload struct {
	Choices []struct {
		Message struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
			FunctionCall *struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function_call"`
		} `json:"message"`
	} `json:"choices"`
}

func toolCallName(body []byte) string {
	var payload chatPayload
	if json.Unmarshal(body, &payload) != nil || len(payload.Choices) == 0 {
		return ""
	}
	message := payload.Choices[0].Message
	if len(message.ToolCalls) > 0 {
		return message.ToolCalls[0].Function.Name
	}
	if message.FunctionCall != nil {
		return message.FunctionCall.Name
	}
	return ""
}

func extractText(body []byte) string {
	var payload chatPayload
	if json.Unmarshal(body, &payload) != nil || len(payload.Choices) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(payload.Choices[0].Message.Content, &text) == nil {
		return text
	}
	return ""
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func ValidateChain(ctx context.Context, candidates []model.Candidate, options CheckOptions) CheckResult {
	limit := options.Attempts
	if limit == 0 {
		limit = 3
	}
	var attempts []Attempt
	deadProviders := map[string]bool{}
	for index := range candidates {
		candidate := candidates[index]
		if deadProviders[candidate.ProviderID] {
			continue
		}
		if len(attempts) >= limit {
			break
		}
		attempt := ValidateCandidate(ctx, candidate, options)
		attempts = append(attempts, attempt)
		if attempt.OK {
			return CheckResult{Candidate: &candidates[index], Attempts: attempts}
		}
		if attempt.AuthFailed {
			deadProviders[candidate.ProviderID] = true
		}
	}
	return CheckResult{Attempts: attempts}
}
