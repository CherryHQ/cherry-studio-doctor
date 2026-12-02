package providers

import (
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func TestRankCandidatesOrdersByDefaultCapabilityPrice(t *testing.T) {
	expensive := 10.0
	cheap := 0.5
	bigContext := int64(128_000)
	candidates := []model.Candidate{
		{ProviderID: "p", ModelID: "plain", PricePerMillion: &cheap},
		{ProviderID: "p", ModelID: "expensive", Capabilities: []string{"function-call", "reasoning"}, ContextWindow: &bigContext, PricePerMillion: &expensive},
		{ProviderID: "p", ModelID: "default-plain"},
		{ProviderID: "p", ModelID: "user-added", IsUserAdded: true, PricePerMillion: &cheap},
	}
	ranked := RankCandidates(candidates, "p::default-plain")
	order := make([]string, len(ranked))
	for index, candidate := range ranked {
		order[index] = candidate.ModelID
	}
	want := []string{"default-plain", "expensive", "plain", "user-added"}
	for index, id := range want {
		if order[index] != id {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}

func TestRankCandidatesPrefersDeepSeek(t *testing.T) {
	cheap := 0.5
	candidates := []model.Candidate{
		{ProviderID: "cherryin", ModelID: "anthropic/claude-fable-5.2"},
		{ProviderID: "cherryin", ModelID: "deepseek/deepseek-v4-flash", PricePerMillion: &cheap},
	}
	ranked := RankCandidates(candidates, "cherryin::anthropic/claude-fable-5.2")
	if ranked[0].ModelID != "deepseek/deepseek-v4-flash" {
		t.Fatalf("deepseek should rank first, got %s", ranked[0].ModelID)
	}
}

func TestRankCandidatesPrefersLatestDeepSeekVersion(t *testing.T) {
	free := 0.0
	paid := 2.0
	candidates := []model.Candidate{
		{ProviderID: "cherryin", ModelID: "agent/deepseek-v3.2(free)", PricePerMillion: &free},
		{ProviderID: "cherryin", ModelID: "deepseek/deepseek-v4.1-flash", PricePerMillion: &paid},
		{ProviderID: "cherryin", ModelID: "deepseek/deepseek-v4-pro", PricePerMillion: &paid},
		{ProviderID: "cherryin", ModelID: "anthropic/claude-fable-5.2"},
	}
	ranked := RankCandidates(candidates, "")
	if ranked[0].ModelID != "deepseek/deepseek-v4.1-flash" {
		t.Fatalf("latest deepseek should rank first, got %s", ranked[0].ModelID)
	}
}

func TestRankCandidatesBreaksPriceTiesStably(t *testing.T) {
	first := 1.0
	second := 1.0
	candidates := []model.Candidate{
		{ProviderID: "p", ModelID: "b", PricePerMillion: &second},
		{ProviderID: "p", ModelID: "a", PricePerMillion: &first},
	}
	ranked := RankCandidates(candidates, "")
	if ranked[0].ModelID != "b" || ranked[1].ModelID != "a" {
		t.Fatalf("tie order changed: %s, %s", ranked[0].ModelID, ranked[1].ModelID)
	}
}

func TestPriceOfSumsInputAndOutput(t *testing.T) {
	input := 1.5
	output := 2.5
	entry := model.Model{Pricing: &model.Pricing{}}
	entry.Pricing.Input.Price = &input
	entry.Pricing.Output.Price = &output
	price := priceOf(entry)
	if price == nil || *price != 4 {
		t.Fatalf("price = %v", price)
	}
	if priceOf(model.Model{}) != nil {
		t.Fatal("model without pricing should have no price")
	}
}
