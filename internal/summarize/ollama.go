package summarize

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// OllamaProvider implements Provider using Ollama API.
type OllamaProvider struct {
	baseURL string
	model   string
	client  *http.Client
}

// NewOllamaProvider creates a new OllamaProvider.
func NewOllamaProvider(baseURL, model string) *OllamaProvider {
	return &OllamaProvider{
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		client:  newProviderHTTPClient(10 * time.Minute), // LLM inference can take a long time
	}
}

type ollamaRequest struct {
	Model  string `json:"model"`
	System string `json:"system"`
	Prompt string `json:"prompt"`
	Stream bool   `json:"stream"`
}

type ollamaResponse struct {
	Response string `json:"response"`
	Done     bool   `json:"done"`
	Error    string `json:"error,omitempty"`
}

// Summarize sends a prompt to Ollama and returns the response.
func (p *OllamaProvider) Summarize(ctx context.Context, req Request) (string, error) {
	content, err := req.userContent()
	if err != nil {
		return "", err
	}
	reqBody := ollamaRequest{
		Model:  p.model,
		System: req.System,
		Prompt: content,
		Stream: false,
	}

	var ollamaResp ollamaResponse
	if err := postJSON(ctx, p.client, "ollama", p.baseURL+"/api/generate", nil, reqBody, &ollamaResp); err != nil {
		return "", err
	}

	if ollamaResp.Error != "" {
		return "", fmt.Errorf("ollama error: %s", ollamaResp.Error)
	}
	if strings.TrimSpace(ollamaResp.Response) == "" {
		return "", fmt.Errorf("ollama returned an empty response")
	}

	return ollamaResp.Response, nil
}
