package providers

import (
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func ptr[T any](value T) *T {
	return &value
}

func TestLoadRegistryFallsBackToEmbedded(t *testing.T) {
	registry := LoadRegistry("/does/not/exist/providers.json")
	if registry == nil || len(registry.Providers) == 0 {
		t.Fatal("embedded registry did not load")
	}
	if LoadRegistry("") == nil {
		t.Fatal("empty path should use the embedded registry")
	}
	if parseRegistry([]byte("{}")) != nil {
		t.Fatal("registry without providers should be rejected")
	}
}

func TestProviderBaseURLPrefersEndpointOverride(t *testing.T) {
	provider := model.Provider{
		ProviderID:      "custom",
		EndpointConfigs: map[string]model.EndpointConfig{"openai-chat-completions": {BaseURL: "https://override.example.com"}},
	}
	if got := ProviderBaseURL(provider, nil, "global"); got != "https://override.example.com" {
		t.Fatalf("override = %q", got)
	}
	registry := &Registry{Providers: []RegistryProvider{{
		ID:              "custom",
		EndpointConfigs: map[string]model.EndpointConfig{"openai-chat-completions": {BaseURL: "https://registry.example.com"}},
	}}}
	if got := ProviderBaseURL(model.Provider{ProviderID: "custom"}, registry, "global"); got != "https://registry.example.com" {
		t.Fatalf("registry base = %q", got)
	}
	if got := ProviderBaseURL(model.Provider{ProviderID: "missing"}, registry, "global"); got != "" {
		t.Fatalf("unknown provider = %q", got)
	}
}

func TestFindRegistryProviderMatchesPreset(t *testing.T) {
	provider := model.Provider{ProviderID: "user-copy", PresetProviderID: ptr("deepseek")}
	registry := &Registry{Providers: []RegistryProvider{{ID: "deepseek"}}}
	found := FindRegistryProvider(registry, provider)
	if found == nil || found.ID != "deepseek" {
		t.Fatalf("found = %+v", found)
	}
}

func TestEndpointBase(t *testing.T) {
	cases := []struct {
		name      string
		candidate model.Candidate
		want      string
	}{
		{"adds version", model.Candidate{ProviderID: "openai", BaseURL: "https://api.example.com"}, "https://api.example.com/v1"},
		{"trims slash", model.Candidate{ProviderID: "openai", BaseURL: "https://api.example.com/"}, "https://api.example.com/v1"},
		{"hash disables version", model.Candidate{ProviderID: "openai", BaseURL: "https://api.example.com/#"}, "https://api.example.com/"},
		{"existing version", model.Candidate{ProviderID: "openai", BaseURL: "https://api.example.com/v1beta"}, "https://api.example.com/v1beta"},
		{"version with path", model.Candidate{ProviderID: "openai", BaseURL: "https://api.example.com/v2/openai"}, "https://api.example.com/v2/openai"},
		{"known no-version provider", model.Candidate{ProviderID: "copilot", BaseURL: "https://api.example.com"}, "https://api.example.com"},
		{"no-version preset", model.Candidate{ProviderID: "user-copy", PresetProviderID: ptr("cherryai"), BaseURL: "https://api.example.com"}, "https://api.example.com"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := EndpointBase(testCase.candidate); got != testCase.want {
				t.Fatalf("EndpointBase = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestBuildCandidatesSkipsUnusableProviders(t *testing.T) {
	disabled := false
	providers := []model.Provider{
		{
			ProviderID:      "good",
			Name:            "Good",
			EndpointConfigs: map[string]model.EndpointConfig{"openai-chat-completions": {BaseURL: "https://good.example.com"}},
			APIKeys:         []model.APIKey{{Key: "sk-good-key", IsEnabled: &disabled}, {Key: "sk-second-key"}},
		},
		{ProviderID: "no-key", APIKeys: []model.APIKey{{Key: "sk-disabled", IsEnabled: &disabled}}},
		{ProviderID: "no-endpoint", APIKeys: []model.APIKey{{Key: "sk-key-present"}}},
	}
	models := []model.Model{
		{ProviderID: "good", ModelID: "good-model", Name: ptr("Friendly Name")},
		{ProviderID: "no-key", ModelID: "keyless"},
		{ProviderID: "no-endpoint", ModelID: "endpointless"},
		{ProviderID: "orphan", ModelID: "orphaned"},
	}
	candidates := BuildCandidates(providers, models, nil, "global")
	if len(candidates) != 1 {
		t.Fatalf("candidates = %+v", candidates)
	}
	if candidates[0].APIKey != "sk-second-key" {
		t.Fatalf("expected the first enabled key, got %q", candidates[0].APIKey)
	}
	if candidates[0].DisplayName != "Friendly Name" || candidates[0].BaseURL != "https://good.example.com" {
		t.Fatalf("candidate = %+v", candidates[0])
	}
}
