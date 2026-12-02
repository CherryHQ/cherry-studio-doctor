package providers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func toolCallServer(t *testing.T, toolName string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode probe body: %v", err)
		}
		if body["tool_choice"] == nil {
			t.Errorf("probe did not force a tool call: %v", body["tool_choice"])
		}
		if request.Header.Get("Authorization") != "Bearer sk-probe-key" {
			t.Errorf("authorization = %q", request.Header.Get("Authorization"))
		}
		writer.Header().Set("Content-Type", "application/json")
		if toolName != "" {
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"tool_calls": []map[string]any{{
							"function": map[string]any{"name": toolName, "arguments": `{"ready":true}`},
						}},
					},
				}},
			})
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK_CHECK"}}},
		})
	}))
}

func probeCandidate(baseURL, providerID, modelID string) model.Candidate {
	return model.Candidate{ProviderID: providerID, ModelID: modelID, BaseURL: baseURL, APIKey: "sk-probe-key"}
}

func TestValidateCandidateAcceptsForcedToolCall(t *testing.T) {
	server := toolCallServer(t, probeTool)
	defer server.Close()
	attempt := ValidateCandidate(t.Context(), probeCandidate(server.URL, "p", "m"), CheckOptions{})
	if !attempt.OK {
		t.Fatalf("attempt = %+v", attempt)
	}
}

func TestValidateCandidateRejectsTextAndUnexpectedTools(t *testing.T) {
	textServer := toolCallServer(t, "")
	defer textServer.Close()
	attempt := ValidateCandidate(t.Context(), probeCandidate(textServer.URL, "p", "m"), CheckOptions{})
	if attempt.OK || !strings.Contains(attempt.Reason, "replied in text") {
		t.Fatalf("text attempt = %+v", attempt)
	}

	toolServer := toolCallServer(t, "some_other_tool")
	defer toolServer.Close()
	attempt = ValidateCandidate(t.Context(), probeCandidate(toolServer.URL, "p", "m"), CheckOptions{})
	if attempt.OK || !strings.Contains(attempt.Reason, "unexpected tool") {
		t.Fatalf("tool attempt = %+v", attempt)
	}
}

func TestValidateCandidateReportsAuthFailureWithoutLeakingKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
		_, _ = writer.Write([]byte("invalid key: sk-probe-key (trace 42)"))
	}))
	defer server.Close()
	attempt := ValidateCandidate(t.Context(), probeCandidate(server.URL, "p", "m"), CheckOptions{})
	if attempt.OK || !attempt.AuthFailed {
		t.Fatalf("attempt = %+v", attempt)
	}
	if strings.Contains(attempt.Reason, "sk-probe-key") {
		t.Fatalf("reason leaked the key: %s", attempt.Reason)
	}
}

func TestValidateCandidateRetriesWithoutForcedToolChoice(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode probe body: %v", err)
		}
		if requests == 1 {
			if _, forced := body["tool_choice"].(map[string]any); !forced {
				t.Errorf("first probe was not forced: %v", body["tool_choice"])
			}
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"error":{"message":"does not support forced tool_choice"}}`))
			return
		}
		if body["tool_choice"] != "auto" {
			t.Errorf("retry tool_choice = %v", body["tool_choice"])
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"tool_calls": []map[string]any{{
						"function": map[string]any{"name": probeTool, "arguments": `{"ready":true}`},
					}},
				},
			}},
		})
	}))
	defer server.Close()

	attempt := ValidateCandidate(t.Context(), probeCandidate(server.URL, "p", "m"), CheckOptions{})
	if !attempt.OK {
		t.Fatalf("attempt = %+v", attempt)
	}
	if requests != 2 {
		t.Fatalf("requests = %d", requests)
	}
}

func TestValidateCandidateHandlesEmptyReply(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()
	attempt := ValidateCandidate(t.Context(), probeCandidate(server.URL, "p", "m"), CheckOptions{})
	if attempt.OK || !strings.Contains(attempt.Reason, "empty reply") {
		t.Fatalf("attempt = %+v", attempt)
	}
}

func TestValidateChainSkipsDeadProviderAndHonorsLimit(t *testing.T) {
	unauthorized := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusForbidden)
	}))
	defer unauthorized.Close()

	failing := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"nope"}}]}`))
	}))
	defer failing.Close()

	candidates := []model.Candidate{
		probeCandidate(unauthorized.URL, "dead", "one"),
		probeCandidate(unauthorized.URL, "dead", "two"),
		probeCandidate(failing.URL, "alive", "one"),
	}
	result := ValidateChain(t.Context(), candidates, CheckOptions{Attempts: 3})
	if len(result.Attempts) != 2 {
		t.Fatalf("attempts = %+v", result.Attempts)
	}
	if result.Attempts[1].Label != "alive::one" {
		t.Fatalf("second attempt skipped the dead provider incorrectly: %+v", result.Attempts)
	}
	if result.Candidate != nil {
		t.Fatal("chain should not have found a candidate")
	}

	threeProviders := []model.Candidate{
		probeCandidate(failing.URL, "a", "one"),
		probeCandidate(failing.URL, "b", "one"),
		probeCandidate(failing.URL, "c", "one"),
	}
	limited := ValidateChain(t.Context(), threeProviders, CheckOptions{Attempts: 2})
	if len(limited.Attempts) != 2 {
		t.Fatalf("chain limit attempts = %+v", limited.Attempts)
	}
}
