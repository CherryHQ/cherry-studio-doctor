package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFilterChatModelsDropsNonChatFamilies(t *testing.T) {
	ids := []string{
		"gpt-4.1-mini",
		"text-embedding-3-large",
		"whisper-1",
		"dall-e-3",
		"gpt-4o-mini-tts",
		"gpt-4.1-mini",
		"  ",
		"o4-mini",
	}
	got := FilterChatModels(ids)
	want := []string{"gpt-4.1-mini", "o4-mini"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("got %v", got)
		}
	}
}

func TestFetchModelIDsReadsTheProviderList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/v1/models" {
			t.Errorf("unexpected request %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("missing authorization header")
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "gpt-4.1-mini"},
				{"id": "text-embedding-3-small"},
				{"id": "gpt-4.1"},
			},
		})
	}))
	defer server.Close()

	ids, err := FetchModelIDs(context.Background(), server.URL+"/v1", "sk-test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "gpt-4.1-mini" || ids[1] != "gpt-4.1" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestFetchModelIDsReportsHTTPFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	if _, err := FetchModelIDs(context.Background(), server.URL, "sk-test", nil); err == nil {
		t.Fatal("expected an error for HTTP 401")
	}
}
