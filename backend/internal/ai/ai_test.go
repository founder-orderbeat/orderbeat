package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFallbackOrderParserAndMultiLLMProviders(t *testing.T) {
	p1 := parseOrderFallback("Send 8 boxes filter coffee to Sharma General Stores")
	if p1.Boxes != 8 || p1.ItemHint != "coffee" || p1.PartyHint != "Sharma" || p1.Ambiguous {
		t.Fatalf("unexpected fallback parse: %+v", p1)
	}

	p2 := parseOrderFallback("Add 12 tea")
	if p2.Boxes != 12 || p2.ItemHint != "tea" || !p2.Ambiguous {
		t.Fatalf("expected ambiguous party flag when party missing, got %+v", p2)
	}

	// Gemini mock
	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"party_hint\":\"Lakshmi\",\"item_hint\":\"tea\",\"boxes\":10,\"confidence\":0.96,\"ambiguity_flag\":false}"}]}}]}`))
	}))
	defer mockGemini.Close()
	gp := NewGeminiProvider("test-key", "gemini-2.0-flash")
	gp.BaseURL = mockGemini.URL
	if raw, err := gp.CompleteJSON(context.Background(), "sys", "10 box tea"); err != nil || raw == "" {
		t.Fatalf("gemini mock failed: err=%v raw=%q", err, raw)
	}

	// OpenAI / Ollama compatible mock
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"party_hint\":\"Sharma\",\"item_hint\":\"coffee\",\"boxes\":4,\"confidence\":0.94,\"ambiguity_flag\":false}"}}]}`))
	}))
	defer mockOpenAI.Close()
	op := NewOpenAIProvider("test-key", mockOpenAI.URL, "gpt-4o-mini")
	if raw, err := op.CompleteJSON(context.Background(), "sys", "4 box coffee"); err != nil || raw == "" {
		t.Fatalf("openai mock failed: err=%v raw=%q", err, raw)
	}

	// Anthropic mock
	mockAnth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":[{"text":"{\"party_hint\":\"Sharma\",\"item_hint\":\"oil\",\"boxes\":6,\"confidence\":0.92,\"ambiguity_flag\":false}"}]}`))
	}))
	defer mockAnth.Close()
	ap := NewAnthropicProvider("test-key", "claude-3-5-sonnet-latest")
	ap.BaseURL = mockAnth.URL
	if raw, err := ap.CompleteJSON(context.Background(), "sys", "6 box oil"); err != nil || raw == "" {
		t.Fatalf("anthropic mock failed: err=%v raw=%q", err, raw)
	}
}
