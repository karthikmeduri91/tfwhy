// Package llm provides a minimal, dependency-free client for the
// Anthropic, OpenAI, and Ollama chat APIs. Bring your own key; nothing
// is sent anywhere unless a provider is configured.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Provider identifies which backend to call.
type Provider string

const (
	ProviderAnthropic Provider = "anthropic"
	ProviderOpenAI    Provider = "openai"
	ProviderOllama    Provider = "ollama"
	ProviderNone      Provider = "none"
)

// Client is a configured LLM backend.
type Client struct {
	Provider Provider
	Model    string
	APIKey   string
	BaseURL  string
	HTTP     *http.Client
}

// Defaults per provider.
const (
	defaultAnthropicModel = "claude-sonnet-5"
	defaultOpenAIModel    = "gpt-4o-mini"
	defaultOllamaModel    = "qwen2.5-coder:7b"
)

// Detect builds a client from flags and environment. Resolution order:
// explicit provider flag; then ANTHROPIC_API_KEY; then OPENAI_API_KEY;
// then a reachable Ollama. Returns a ProviderNone client when nothing
// is configured — callers then run offline.
func Detect(providerFlag, modelFlag string) *Client {
	c := &Client{HTTP: &http.Client{Timeout: 120 * time.Second}}

	pick := func(p Provider) *Client {
		c.Provider = p
		c.Model = modelFlag
		switch p {
		case ProviderAnthropic:
			c.APIKey = keyFromEnv("ANTHROPIC_API_KEY")
			c.BaseURL = envOr("ANTHROPIC_BASE_URL", "https://api.anthropic.com")
			if c.Model == "" {
				c.Model = envOr("TFWHY_MODEL", defaultAnthropicModel)
			}
		case ProviderOpenAI:
			c.APIKey = keyFromEnv("OPENAI_API_KEY")
			c.BaseURL = envOr("OPENAI_BASE_URL", "https://api.openai.com")
			if c.Model == "" {
				c.Model = envOr("TFWHY_MODEL", defaultOpenAIModel)
			}
		case ProviderOllama:
			c.BaseURL = envOr("OLLAMA_HOST", "http://localhost:11434")
			if !strings.HasPrefix(c.BaseURL, "http") {
				c.BaseURL = "http://" + c.BaseURL
			}
			if c.Model == "" {
				c.Model = envOr("TFWHY_MODEL", defaultOllamaModel)
			}
		}
		return c
	}

	switch strings.ToLower(providerFlag) {
	case "anthropic", "claude":
		return pick(ProviderAnthropic)
	case "openai", "gpt":
		return pick(ProviderOpenAI)
	case "ollama", "local":
		return pick(ProviderOllama)
	case "none", "offline":
		c.Provider = ProviderNone
		return c
	}

	if keyFromEnv("ANTHROPIC_API_KEY") != "" {
		return pick(ProviderAnthropic)
	}
	if keyFromEnv("OPENAI_API_KEY") != "" {
		return pick(ProviderOpenAI)
	}
	if ollamaReachable(envOr("OLLAMA_HOST", "http://localhost:11434")) {
		return pick(ProviderOllama)
	}
	c.Provider = ProviderNone
	return c
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// keyFromEnv reads NAME, falling back to a file named by NAME_FILE —
// the docker-secrets convention, so any secret manager that can
// materialize a file or tmpfs mount (pass, sops+age, Vault agent,
// Infisical, Kubernetes secrets) works without the key ever sitting in
// the environment or shell history.
func keyFromEnv(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	if path := os.Getenv(name + "_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	return ""
}

func ollamaReachable(host string) bool {
	if !strings.HasPrefix(host, "http") {
		host = "http://" + host
	}
	client := &http.Client{Timeout: 700 * time.Millisecond}
	resp, err := client.Get(host + "/api/tags")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// Available reports whether the client can actually make a call.
func (c *Client) Available() bool {
	switch c.Provider {
	case ProviderAnthropic, ProviderOpenAI:
		return c.APIKey != ""
	case ProviderOllama:
		return true
	default:
		return false
	}
}

// Complete sends a system+user prompt and returns the model's text.
func (c *Client) Complete(ctx context.Context, system, user string) (string, error) {
	switch c.Provider {
	case ProviderAnthropic:
		return c.anthropic(ctx, system, user)
	case ProviderOpenAI:
		return c.openaiChat(ctx, system, user)
	case ProviderOllama:
		return c.ollamaChat(ctx, system, user)
	default:
		return "", fmt.Errorf("no LLM provider configured")
	}
}

func (c *Client) post(ctx context.Context, url string, headers map[string]string, body any) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		msg := string(data)
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return nil, fmt.Errorf("%s returned HTTP %d: %s", c.Provider, resp.StatusCode, msg)
	}
	return data, nil
}

func (c *Client) anthropic(ctx context.Context, system, user string) (string, error) {
	data, err := c.post(ctx, c.BaseURL+"/v1/messages", map[string]string{
		"x-api-key":         c.APIKey,
		"anthropic-version": "2023-06-01",
	}, map[string]any{
		"model":      c.Model,
		"max_tokens": 2048,
		"system":     system,
		"messages":   []map[string]string{{"role": "user", "content": user}},
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, blk := range out.Content {
		if blk.Type == "text" {
			sb.WriteString(blk.Text)
		}
	}
	return sb.String(), nil
}

func (c *Client) openaiChat(ctx context.Context, system, user string) (string, error) {
	data, err := c.post(ctx, c.BaseURL+"/v1/chat/completions", map[string]string{
		"Authorization": "Bearer " + c.APIKey,
	}, map[string]any{
		"model": c.Model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("openai returned no choices")
	}
	return out.Choices[0].Message.Content, nil
}

func (c *Client) ollamaChat(ctx context.Context, system, user string) (string, error) {
	data, err := c.post(ctx, c.BaseURL+"/api/chat", nil, map[string]any{
		"model":  c.Model,
		"stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	return out.Message.Content, nil
}
