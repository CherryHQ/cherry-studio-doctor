package session

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
)

func (s *Session) recordAttempt(attempt providers.Attempt) {
	s.mu.Lock()
	s.attempts = append(s.attempts, attempt)
	for index := range s.views {
		if s.views[index].Label == attempt.Label {
			if attempt.OK {
				s.views[index].Status = "ok"
				s.views[index].Reason = ""
			} else {
				s.views[index].Status = "failed"
				s.views[index].Reason = attempt.Reason
			}
		}
	}
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "model", Name: attempt.Label, Summary: attempt.Reason, OK: attempt.OK})
}

// discoverModels asks every enabled provider for its own model list and appends
// chat-capable extras after the configured candidates, so validation can fall
// back onto a model that was never materialized in the local database.
func (s *Session) discoverModels(ctx context.Context, providerRows []model.Provider, candidates []model.Candidate) []model.Candidate {
	representative := map[string]model.Candidate{}
	var order []string
	existing := map[string]map[string]bool{}
	for _, provider := range providerRows {
		apiKey := providers.EnabledAPIKey(provider)
		baseURL := providers.ProviderBaseURL(provider, s.registry, "global")
		if apiKey == "" || baseURL == "" {
			continue
		}
		if _, ok := representative[provider.ProviderID]; !ok {
			representative[provider.ProviderID] = model.Candidate{
				ProviderID:       provider.ProviderID,
				PresetProviderID: provider.PresetProviderID,
				ProviderName:     provider.Name,
				BaseURL:          baseURL,
				APIKey:           apiKey,
			}
			order = append(order, provider.ProviderID)
		}
	}
	for _, candidate := range candidates {
		if _, ok := representative[candidate.ProviderID]; !ok {
			continue
		}
		if existing[candidate.ProviderID] == nil {
			existing[candidate.ProviderID] = map[string]bool{}
		}
		existing[candidate.ProviderID][candidate.ModelID] = true
	}
	if len(order) == 0 {
		return candidates
	}

	var mu sync.Mutex
	listed := map[string][]string{}
	var wait sync.WaitGroup
	for _, providerID := range order {
		entry := representative[providerID]
		wait.Add(1)
		go func() {
			defer wait.Done()
			ids, err := providers.FetchModelIDs(ctx, providers.EndpointBase(entry), entry.APIKey, nil)
			if err != nil || len(ids) == 0 {
				return
			}
			mu.Lock()
			listed[providerID] = ids
			mu.Unlock()
		}()
	}
	wait.Wait()

	const perProviderCap = 40
	var extra []model.Candidate
	for _, providerID := range order {
		entry := representative[providerID]
		if existing[providerID] == nil {
			existing[providerID] = map[string]bool{}
		}
		added := 0
		for _, modelID := range listed[providerID] {
			if existing[providerID][modelID] {
				continue
			}
			existing[providerID][modelID] = true
			extra = append(extra, model.Candidate{
				ProviderID:       entry.ProviderID,
				PresetProviderID: entry.PresetProviderID,
				ProviderName:     entry.ProviderName,
				ModelID:          modelID,
				DisplayName:      modelID,
				BaseURL:          entry.BaseURL,
				APIKey:           entry.APIKey,
				Discovered:       true,
			})
			added++
			if added >= perProviderCap {
				break
			}
		}
		if added > 0 {
			if s.cfg.Locale == "zh" {
				s.log(fmt.Sprintf("从 %s 加载了 %d 个可选模型。", entry.ProviderName, added))
			} else {
				s.log(fmt.Sprintf("Loaded %d extra models from %s.", added, entry.ProviderName))
			}
		}
	}
	if len(extra) == 0 {
		return candidates
	}
	return append(candidates, extra...)
}

func (s *Session) findCandidate(label string) *model.Candidate {
	for index := range s.candidates {
		candidate := &s.candidates[index]
		if label == "" || label == candidate.ProviderID+"::"+candidate.ModelID || label == candidate.ModelID {
			return candidate
		}
	}
	return nil
}

func (s *Session) candidateView(label string) *CandidateView {
	for index := range s.views {
		if s.views[index].Label == label {
			return &s.views[index]
		}
	}
	return nil
}

func (s *Session) validRisk(provided string) bool {
	// The old phrases stay accepted so existing scripts keep working.
	switch strings.TrimSpace(provided) {
	case "修复", "repair", "我已知晓", "I understand":
		return true
	}
	return false
}

type ManualModelRequest struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"baseUrl"`
	APIKey   string `json:"apiKey"`
}

func (s *Session) manualCandidate(request ManualModelRequest) (model.Candidate, error) {
	providerName := strings.TrimSpace(request.Provider)
	modelID := strings.TrimSpace(request.Model)
	baseURL := strings.TrimSpace(request.BaseURL)
	apiKey := strings.TrimSpace(request.APIKey)
	if providerName == "" || modelID == "" {
		return model.Candidate{}, errors.New(s.text("provider and model are required", "请填写服务商和模型"))
	}
	if strings.Contains(providerName, "::") || strings.Contains(modelID, "::") {
		return model.Candidate{}, errors.New(s.text("provider and model cannot contain ::", "服务商和模型不能包含 ::"))
	}
	providerID := providerName
	displayProvider := providerName
	var preset *string
	if entry := providers.FindRegistryProviderByName(s.registry, providerName); entry != nil {
		providerID = entry.ID
		displayProvider = entry.Name
		id := entry.ID
		preset = &id
		if baseURL == "" {
			baseURL = providers.RegistryBaseURL(entry, "global")
		}
	}
	if baseURL == "" {
		return model.Candidate{}, errors.New(s.text("Base URL is required for a custom provider", "自定义服务商需要填写 Base URL"))
	}
	normalized, err := normalizeManualBaseURL(baseURL)
	if err != nil {
		return model.Candidate{}, errors.New(s.text(
			"Base URL must be an http:// or https:// address without query parameters or credentials",
			"Base URL 必须是不含查询参数和账号密码的 http:// 或 https:// 地址",
		))
	}
	return model.Candidate{
		ProviderID:       providerID,
		PresetProviderID: preset,
		ProviderName:     displayProvider,
		ModelID:          modelID,
		DisplayName:      modelID,
		BaseURL:          normalized,
		APIKey:           apiKey,
		IsUserAdded:      true,
	}, nil
}

func normalizeManualBaseURL(raw string) (string, error) {
	keepHash := strings.HasSuffix(raw, "#")
	value := strings.TrimRight(strings.TrimSuffix(raw, "#"), "/")
	value = strings.TrimRight(strings.TrimSuffix(value, "/chat/completions"), "/")
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.User != nil || parsed.Fragment != "" {
		return "", errors.New("invalid base URL")
	}
	if keepHash {
		return value + "#", nil
	}
	return value, nil
}

// AddManualModel lets the user supply a provider and model when the app has no
// usable candidates; it validates the endpoint before making it selectable.
func (s *Session) AddManualModel(ctx context.Context, request ManualModelRequest) (string, error) {
	candidate, err := s.manualCandidate(request)
	if err != nil {
		return "", err
	}
	s.runMu.Lock()
	running := s.running
	s.runMu.Unlock()
	s.mu.Lock()
	modelFree := s.recovery != nil || s.busy != nil || s.permissions != nil || s.journal != nil ||
		(s.migration != nil && s.migration.View.Repairable) ||
		(s.migration == nil && s.interrupted != nil && len(s.interrupted.Running) > 0)
	if s.phase != PhaseReady || modelFree || running {
		s.mu.Unlock()
		return "", errors.New(s.text("models can only be added before the repair starts", "只能在修复开始前添加模型"))
	}
	label := candidate.Label()
	replaced := false
	for index := range s.candidates {
		if s.candidates[index].Label() == label {
			s.candidates[index] = candidate
			replaced = true
			break
		}
	}
	if !replaced {
		s.candidates = append(s.candidates, candidate)
	}
	view := CandidateView{
		Label:        label,
		ProviderID:   candidate.ProviderID,
		ProviderName: candidate.ProviderName,
		ModelID:      candidate.ModelID,
		DisplayName:  candidate.DisplayName,
		IsUserAdded:  true,
		Status:       "unvalidated",
	}
	found := false
	for index := range s.views {
		if s.views[index].Label == label {
			s.views[index] = view
			found = true
			break
		}
	}
	if !found {
		s.views = append(s.views, view)
	}
	if s.recommended == label {
		s.recommended = ""
	}
	if s.selected == label {
		s.selected = ""
	}
	s.secrets.Add(candidate.APIKey)
	s.mu.Unlock()
	s.emit()

	attempt := providers.ValidateCandidate(ctx, candidate, providers.CheckOptions{Timeout: 30 * time.Second})
	s.recordAttempt(attempt)
	if !attempt.OK {
		return "", errors.New(s.text("model validation failed: ", "模型验证失败：") + attempt.Reason)
	}
	s.mu.Lock()
	s.selected = label
	s.mu.Unlock()
	s.emit()
	return label, nil
}
