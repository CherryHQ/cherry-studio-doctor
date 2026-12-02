package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ModelListTimeout bounds one provider's listing call so discovery never stalls
// diagnosis behind an unreachable endpoint.
const ModelListTimeout = 8 * time.Second

// Non-chat model families that cannot answer a tool-call probe; listing them
// would only waste validation attempts.
var nonChatModel = []string{
	"embed", "bge", "rerank", "whisper", "tts", "dall-e", "gpt-image", "flux", "seedream", "seededit",
	"moderation", "image", "audio", "video", "speech", "transcri", "realtime", "sora", "guard", "ocr",
}

func FetchModelIDs(ctx context.Context, baseURL, apiKey string, client *http.Client) ([]string, error) {
	if client == nil {
		client = &http.Client{Timeout: ModelListTimeout}
	}
	requestCtx, cancel := context.WithTimeout(ctx, ModelListTimeout)
	defer cancel()

	endpoint := strings.TrimRight(baseURL, "/") + "/models"
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+apiKey)

	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("model list returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(payload.Data))
	for _, entry := range payload.Data {
		ids = append(ids, entry.ID)
	}
	return FilterChatModels(ids), nil
}

func FilterChatModels(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || !isChatModel(id) {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func isChatModel(id string) bool {
	lower := strings.ToLower(id)
	for _, token := range nonChatModel {
		if strings.Contains(lower, token) {
			return false
		}
	}
	return true
}
