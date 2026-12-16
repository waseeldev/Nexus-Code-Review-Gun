package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
)

func init() {
	Register("anthropic", func(cfg ModelConfig, _ *slog.Logger) (Client, error) { return newAnthropic(cfg) })
}

type anthropicClient struct {
	cfg     ModelConfig
	url     string
	headers map[string]string
	hc      *http.Client

	noForcedTool atomic.Bool // the model rejected a forced tool call
}

func newAnthropic(cfg ModelConfig) (*anthropicClient, error) {
	key := resolveKey(cfg, "ANTHROPIC_API_KEY")
	if key == "" {
		return nil, fmt.Errorf("API key missing: set ANTHROPIC_API_KEY or api_key/api_key_env")
	}
	base := firstNonEmpty(cfg.BaseURL, os.Getenv("ANTHROPIC_BASE_URL"), "https://api.anthropic.com")
	return &anthropicClient{
		cfg: cfg,
		url: strings.TrimRight(base, "/") + "/v1/messages",
		headers: mergeHeaders(map[string]string{
			"x-api-key":         key,
			"anthropic-version": "2023-06-01",
		}, cfg.Headers),
		hc: &http.Client{Timeout: cfg.Timeout, CheckRedirect: sameHostRedirects},
	}, nil
}

func (c *anthropicClient) Name() string { return "anthropic:" + c.cfg.Model }

// StructuredMode implements StructuredReporter: forced_tool until the
// model rejects forced tool use, then auto_tool.
func (c *anthropicClient) StructuredMode() string {
	if c.noForcedTool.Load() {
		return "auto_tool"
	}
	return "forced_tool"
}

type anthropicResponse struct {
	Model      string `json:"model"`
	StopReason string `json:"stop_reason"`
	Content    []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content"`
	Usage struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// Complete forces the tool call where the model allows it. Newer models
// (Claude Sonnet 5.5, Opus 5.5, Fable 5.1 and later) answer 400 to that: it
// is detected on the first call and remembered.
func (c *anthropicClient) Complete(ctx context.Context, req Request) (*Response, error) {
	forced := req.Schema != nil && !c.noForcedTool.Load()
	resp, err := c.messages(ctx, req, forced)
	var ae *APIError
	if forced && errors.As(err, &ae) && ae.StatusCode == http.StatusBadRequest && strings.Contains(ae.Body, "tool_choice") {
		c.noForcedTool.Store(true)
		return c.messages(ctx, req, false)
	}
	return resp, err
}

func (c *anthropicClient) messages(ctx context.Context, req Request, forced bool) (*Response, error) {
	msgs := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		var content any = m.Content
		if prefix, rest := m.splitCache(); prefix != "" {
			// The cache covers everything before the mark: tools, system, prefix.
			content = []map[string]any{
				{"type": "text", "text": prefix, "cache_control": map[string]any{"type": "ephemeral"}},
				{"type": "text", "text": rest},
			}
		}
		msgs = append(msgs, map[string]any{"role": string(m.Role), "content": content})
	}
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = c.cfg.MaxTokens
	}
	body := map[string]any{"model": c.cfg.Model, "max_tokens": maxTok, "messages": msgs}
	system := req.System
	if t := firstTemp(req.Temperature, c.cfg.Temperature); t != nil {
		body["temperature"] = *t
	}
	if req.Schema != nil {
		// The tool input is the JSON object.
		name := schemaName(req.Schema)
		body["tools"] = []map[string]any{{
			"name":         name,
			"description":  firstNonEmpty(req.Schema.Description, "Return the result."),
			"input_schema": req.Schema.JSON,
		}}
		if forced {
			body["tool_choice"] = map[string]any{"type": "tool", "name": name}
		} else {
			body["tool_choice"] = map[string]any{"type": "auto", "disable_parallel_tool_use": true}
			system += "\n\nGive your whole answer as one call of the `" + name + "` tool. Do not answer in text."
		}
	}
	if system != "" {
		body["system"] = system
	}
	var out anthropicResponse
	if err := httpJSON(ctx, c.hc, "anthropic", c.url, c.headers, body, &out); err != nil {
		return nil, err
	}
	resp := &Response{
		Model:      firstNonEmpty(out.Model, c.cfg.Model),
		StopReason: out.StopReason,
		Usage: Usage{
			InputTokens:       out.Usage.InputTokens + out.Usage.CacheReadInputTokens + out.Usage.CacheCreationInputTokens,
			OutputTokens:      out.Usage.OutputTokens,
			CachedInputTokens: out.Usage.CacheReadInputTokens,
		},
	}
	// A forced tool call cut off by max_tokens carries partial input.
	if err := truncated(c.Name(), req, c.cfg.MaxTokens, out.StopReason, out.Usage.OutputTokens); err != nil {
		return nil, err
	}
	var text strings.Builder
	for _, b := range out.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			if req.Schema != nil && resp.JSON == nil {
				resp.JSON = b.Input
			}
		}
	}
	resp.Text = text.String()
	if req.Schema != nil && resp.JSON == nil {
		raw, err := ExtractJSON(resp.Text)
		if err != nil {
			return nil, fmt.Errorf("%s (stop_reason=%s): %w", c.Name(), out.StopReason, err)
		}
		resp.JSON = raw
	}
	return resp, nil
}
