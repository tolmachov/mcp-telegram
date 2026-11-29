package summarize

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// geminiAPIURLFormat is the REST endpoint for generateContent, parameterised
// by model name. The API key is sent via the x-goog-api-key header instead
// of the ?key= query parameter so it never ends up in URLs that leak into
// *url.Error messages, HTTP trace logs, or upstream proxy access logs.
const geminiAPIURLFormat = "https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent"

// GeminiProvider implements Provider using Google Gemini API.
type GeminiProvider struct {
	apiKey string
	model  string
	client *http.Client
}

// NewGeminiProvider creates a new GeminiProvider. When model is empty it
// defaults to gemini-flash-latest — the alias that always tracks the current
// GA flash model. Pinning an older model (e.g. gemini-2.0-flash) eventually
// breaks: Google restricts superseded models to "existing users" and a new
// API consumer then gets 404 "no longer available to new users"; the alias
// sidesteps that class of failure.
func NewGeminiProvider(apiKey, model string) *GeminiProvider {
	if model == "" {
		model = "gemini-flash-latest"
	}
	return &GeminiProvider{
		apiKey: apiKey,
		model:  model,
		client: newProviderHTTPClient(10 * time.Minute),
	}
}

type geminiRequest struct {
	SystemInstruction *geminiContent  `json:"system_instruction"`
	Contents          []geminiContent `json:"contents"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiResponse struct {
	Candidates []geminiCandidate `json:"candidates"`
	Error      *geminiError      `json:"error,omitempty"`
}

type geminiCandidate struct {
	Content geminiContent `json:"content"`
}

type geminiError struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

func (e *geminiError) Error() string {
	return fmt.Sprintf("%s (code: %d)", e.Message, e.Code)
}

// Summarize sends a prompt to Gemini and returns the response.
func (p *GeminiProvider) Summarize(ctx context.Context, req Request) (string, error) {
	content, err := req.userContent()
	if err != nil {
		return "", err
	}
	reqBody := geminiRequest{
		SystemInstruction: &geminiContent{Parts: []geminiPart{{Text: req.System}}},
		Contents: []geminiContent{
			{
				Role: "user",
				Parts: []geminiPart{
					{Text: content},
				},
			},
		},
	}

	endpoint := fmt.Sprintf(geminiAPIURLFormat, url.PathEscape(p.model))
	var geminiResp geminiResponse
	if err := postJSON(ctx, p.client, "gemini", endpoint, map[string]string{
		"x-goog-api-key": p.apiKey,
	}, reqBody, &geminiResp); err != nil {
		return "", err
	}

	if geminiResp.Error != nil {
		return "", fmt.Errorf("gemini: %w", geminiResp.Error)
	}

	if len(geminiResp.Candidates) == 0 {
		return "", fmt.Errorf("no candidates in response")
	}

	if len(geminiResp.Candidates[0].Content.Parts) == 0 {
		return "", fmt.Errorf("no parts in response content")
	}

	var textParts []string
	for _, part := range geminiResp.Candidates[0].Content.Parts {
		text := strings.TrimSpace(part.Text)
		if text == "" {
			continue
		}
		textParts = append(textParts, text)
	}
	if len(textParts) == 0 {
		return "", fmt.Errorf("no text parts in response content")
	}

	return strings.Join(textParts, "\n\n"), nil
}
