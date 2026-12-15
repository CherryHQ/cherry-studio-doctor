package providers

import (
	"embed"
	"encoding/json"
	"os"
	"regexp"
	"strings"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

//go:embed providers.json
var embedded embed.FS

type RegistryProvider struct {
	ID                  string                          `json:"id"`
	Name                string                          `json:"name"`
	DefaultChatEndpoint string                          `json:"defaultChatEndpoint"`
	AvailableInEditions []string                        `json:"availableInEditions"`
	EndpointConfigs     map[string]model.EndpointConfig `json:"endpointConfigs"`
}

type Registry struct {
	Version   string             `json:"version"`
	Providers []RegistryProvider `json:"providers"`
}

func LoadRegistry(file string) *Registry {
	if file != "" {
		if data, err := os.ReadFile(file); err == nil {
			if registry := parseRegistry(data); registry != nil {
				return registry
			}
		}
	}
	data, err := embedded.ReadFile("providers.json")
	if err != nil {
		return nil
	}
	return parseRegistry(data)
}

func parseRegistry(data []byte) *Registry {
	var registry Registry
	if json.Unmarshal(data, &registry) != nil || registry.Providers == nil {
		return nil
	}
	return &registry
}

func FindRegistryProvider(registry *Registry, provider model.Provider) *RegistryProvider {
	if registry == nil {
		return nil
	}
	for index := range registry.Providers {
		entry := &registry.Providers[index]
		if entry.ID == provider.ProviderID {
			return entry
		}
		if provider.PresetProviderID != nil && entry.ID == *provider.PresetProviderID {
			return entry
		}
	}
	return nil
}

func FindRegistryProviderByName(registry *Registry, name string) *RegistryProvider {
	if registry == nil {
		return nil
	}
	for index := range registry.Providers {
		entry := &registry.Providers[index]
		if strings.EqualFold(entry.ID, name) || strings.EqualFold(entry.Name, name) {
			return entry
		}
	}
	return nil
}

func RegistryBaseURL(entry *RegistryProvider, edition string) string {
	if entry == nil {
		return ""
	}
	endpoint, ok := entry.EndpointConfigs["openai-chat-completions"]
	if !ok || endpoint.BaseURL == "" {
		return ""
	}
	if len(entry.AvailableInEditions) == 0 || contains(entry.AvailableInEditions, edition) {
		return endpoint.BaseURL
	}
	return endpoint.BaseURL
}

func ProviderBaseURL(provider model.Provider, registry *Registry, edition string) string {
	if endpoint, ok := provider.EndpointConfigs["openai-chat-completions"]; ok && endpoint.BaseURL != "" {
		return endpoint.BaseURL
	}
	return RegistryBaseURL(FindRegistryProvider(registry, provider), edition)
}

var noVersionProviders = map[string]bool{
	"copilot": true, "cherryai": true, "perplexity": true, "newapi": true, "new-api": true, "azure-openai": true,
}

var versionSegment = regexp.MustCompile(`(?i)/v\d+(?:alpha|beta)?(?:/|$)`)

func EndpointBase(candidate model.Candidate) string {
	normalized := strings.TrimRight(strings.TrimSpace(candidate.BaseURL), "/")
	if strings.HasSuffix(normalized, "#") {
		return strings.TrimSuffix(normalized, "#")
	}
	if noVersionProviders[candidate.ProviderID] || (candidate.PresetProviderID != nil && noVersionProviders[*candidate.PresetProviderID]) {
		return normalized
	}
	if versionSegment.MatchString(normalized) {
		return normalized
	}
	return normalized + "/v1"
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
