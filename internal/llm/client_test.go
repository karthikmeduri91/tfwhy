package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func newTestClient(p Provider, baseURL string) *Client {
	return &Client{
		Provider: p,
		Model:    "test-model",
		APIKey:   "test-key",
		BaseURL:  baseURL,
		HTTP:     &http.Client{Timeout: 5 * time.Second},
	}
}

func TestAnthropicComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "test-key" || r.Header.Get("anthropic-version") == "" {
			t.Error("missing anthropic headers")
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["system"] != "sys" {
			t.Errorf("system = %v", body["system"])
		}
		json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]string{{"type": "text", "text": "hello "}, {"type": "text", "text": "world"}},
		})
	}))
	defer srv.Close()

	got, err := newTestClient(ProviderAnthropic, srv.URL).Complete(context.Background(), "sys", "user")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello world" {
		t.Errorf("got %q", got)
	}
}

func TestOpenAIComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("missing bearer token")
		}
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": "answer"}}},
		})
	}))
	defer srv.Close()

	got, err := newTestClient(ProviderOpenAI, srv.URL).Complete(context.Background(), "sys", "user")
	if err != nil {
		t.Fatal(err)
	}
	if got != "answer" {
		t.Errorf("got %q", got)
	}
}

func TestOllamaComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("path = %s", r.URL.Path)
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != false {
			t.Error("stream should be false")
		}
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"role": "assistant", "content": "local answer"},
		})
	}))
	defer srv.Close()

	got, err := newTestClient(ProviderOllama, srv.URL).Complete(context.Background(), "sys", "user")
	if err != nil {
		t.Fatal(err)
	}
	if got != "local answer" {
		t.Errorf("got %q", got)
	}
}

func TestHTTPErrorSurfaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	_, err := newTestClient(ProviderAnthropic, srv.URL).Complete(context.Background(), "s", "u")
	if err == nil {
		t.Fatal("expected error on 401")
	}
}

func TestDetect(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OLLAMA_HOST", "http://127.0.0.1:1") // unreachable

	if c := Detect("", ""); c.Provider != ProviderNone {
		t.Errorf("no env: provider = %s, want none", c.Provider)
	}

	t.Setenv("OPENAI_API_KEY", "sk-x")
	if c := Detect("", ""); c.Provider != ProviderOpenAI || !c.Available() {
		t.Errorf("openai env: provider = %s", c.Provider)
	}

	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-x")
	c := Detect("", "")
	if c.Provider != ProviderAnthropic {
		t.Errorf("anthropic wins: provider = %s", c.Provider)
	}
	if c.Model != "claude-sonnet-5" {
		t.Errorf("default model = %s", c.Model)
	}

	// _FILE variant (docker-secrets / secret-manager convention).
	t.Setenv("ANTHROPIC_API_KEY", "")
	keyFile := t.TempDir() + "/key"
	if err := os.WriteFile(keyFile, []byte("sk-ant-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTHROPIC_API_KEY_FILE", keyFile)
	if c := Detect("", ""); c.Provider != ProviderAnthropic || c.APIKey != "sk-ant-from-file" {
		t.Errorf("_FILE key: provider=%s key=%q", c.Provider, c.APIKey)
	}
	t.Setenv("ANTHROPIC_API_KEY_FILE", "")

	// Explicit flag beats env detection.
	if c := Detect("openai", "gpt-4o"); c.Provider != ProviderOpenAI || c.Model != "gpt-4o" {
		t.Errorf("flag override failed: %s/%s", c.Provider, c.Model)
	}
	if c := Detect("none", ""); c.Provider != ProviderNone {
		t.Errorf("provider=none failed: %s", c.Provider)
	}
}
