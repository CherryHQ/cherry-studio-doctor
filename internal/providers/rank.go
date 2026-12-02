package providers

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func EnabledAPIKey(provider model.Provider) string {
	for _, entry := range provider.APIKeys {
		if entry.IsEnabled != nil && !*entry.IsEnabled {
			continue
		}
		if entry.Key != "" {
			return entry.Key
		}
	}
	return ""
}

func BuildCandidates(providers []model.Provider, models []model.Model, registry *Registry, edition string) []model.Candidate {
	var candidates []model.Candidate
	for _, entry := range models {
		providerIndex := -1
		for index := range providers {
			if providers[index].ProviderID == entry.ProviderID {
				providerIndex = index
				break
			}
		}
		if providerIndex < 0 {
			continue
		}
		provider := providers[providerIndex]
		apiKey := EnabledAPIKey(provider)
		if apiKey == "" {
			continue
		}
		baseURL := ProviderBaseURL(provider, registry, edition)
		if baseURL == "" {
			continue
		}
		candidate := model.Candidate{
			ProviderID:       provider.ProviderID,
			PresetProviderID: provider.PresetProviderID,
			ProviderName:     provider.Name,
			ModelID:          entry.ModelID,
			DisplayName:      entry.ModelID,
			BaseURL:          baseURL,
			APIKey:           apiKey,
			Capabilities:     entry.Capabilities,
			ContextWindow:    entry.ContextWindow,
			PricePerMillion:  priceOf(entry),
			IsUserAdded:      entry.IsUserAdded,
		}
		if entry.Name != nil && *entry.Name != "" {
			candidate.DisplayName = *entry.Name
		}
		candidates = append(candidates, candidate)
	}
	return candidates
}

func priceOf(entry model.Model) *float64 {
	if entry.Pricing == nil {
		return nil
	}
	input := entry.Pricing.Input.Price
	output := entry.Pricing.Output.Price
	if input == nil && output == nil {
		return nil
	}
	value := 0.0
	if input != nil {
		value += *input
	}
	if output != nil {
		value += *output
	}
	return &value
}

func RankCandidates(candidates []model.Candidate, defaultModelID string) []model.Candidate {
	indexed := make([]struct {
		candidate model.Candidate
		index     int
	}, len(candidates))
	for index, candidate := range candidates {
		indexed[index].candidate = candidate
		indexed[index].index = index
	}
	sort.SliceStable(indexed, func(left, right int) bool {
		a := indexed[left].candidate
		b := indexed[right].candidate
		aPreferred := isPreferredFamily(a)
		bPreferred := isPreferredFamily(b)
		if aPreferred != bPreferred {
			return aPreferred
		}
		if aPreferred {
			if version := compareDeepSeekVersions(a.ModelID, b.ModelID); version != 0 {
				return version > 0
			}
		}
		aDefault := isDefault(a, defaultModelID)
		bDefault := isDefault(b, defaultModelID)
		if aDefault != bDefault {
			return aDefault
		}
		if scoreA, scoreB := capabilityScore(a), capabilityScore(b); scoreA != scoreB {
			return scoreB < scoreA
		}
		priceA := infiniteIfNil(a.PricePerMillion)
		priceB := infiniteIfNil(b.PricePerMillion)
		if priceA != priceB {
			return priceA < priceB
		}
		if a.IsUserAdded != b.IsUserAdded {
			return !a.IsUserAdded
		}
		return indexed[left].index < indexed[right].index
	})
	out := make([]model.Candidate, len(indexed))
	for index, entry := range indexed {
		out[index] = entry.candidate
	}
	return out
}

func isPreferredFamily(candidate model.Candidate) bool {
	return strings.Contains(strings.ToLower(candidate.ProviderID+"::"+candidate.ModelID), "deepseek")
}

var deepSeekVersionPattern = regexp.MustCompile(`(?i)deepseek-v(\d+)(?:\.(\d+))?`)

func deepSeekVersion(modelID string) (major, minor int, ok bool) {
	match := deepSeekVersionPattern.FindStringSubmatch(modelID)
	if match == nil {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(match[1])
	if match[2] != "" {
		minor, _ = strconv.Atoi(match[2])
	}
	return major, minor, true
}

func compareDeepSeekVersions(a, b string) int {
	aMajor, aMinor, aOK := deepSeekVersion(a)
	bMajor, bMinor, bOK := deepSeekVersion(b)
	if !aOK || !bOK {
		return 0
	}
	if aMajor != bMajor {
		return aMajor - bMajor
	}
	return aMinor - bMinor
}

func isDefault(candidate model.Candidate, defaultModelID string) bool {
	if defaultModelID == "" {
		return false
	}
	return defaultModelID == candidate.ModelID || defaultModelID == candidate.ProviderID+"::"+candidate.ModelID
}

func capabilityScore(candidate model.Candidate) int {
	score := 0
	for _, capability := range candidate.Capabilities {
		switch capability {
		case "function-call":
			score += 2
		case "reasoning":
			score++
		}
	}
	if candidate.ContextWindow != nil && *candidate.ContextWindow >= 100_000 {
		score++
	}
	return score
}

func infiniteIfNil(value *float64) float64 {
	if value == nil {
		return 1e308
	}
	return *value
}
