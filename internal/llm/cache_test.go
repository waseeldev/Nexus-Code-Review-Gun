package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var cachedReq = Request{System: "sys", Schema: testSchema,
	Messages: []Message{{Role: User, Content: "shared header, batch 1", CachePrefix: "shared header, "}}}

// Newer Claude models answer 400 to a forced tool call.
func TestAnthropicForcedToolRejected(t *testing.T) {
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, body)
		if body["tool_choice"].(map[string]any)["type"] != "auto" {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"tool_choice: type \"tool\" and \"any\" are not supported for this model."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"stop_reason":"tool_use","content":[{"type":"thinking","thinking":""},{"type":"tool_use","name":"result","input":{"ok":true}}]}`)
	}))
	t.Cleanup(srv.Close)
	c, err := New(ModelConfig{Provider: "anthropic", Model: "claude-x", APIKey: "k", BaseURL: srv.URL, MaxRetries: -1}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		resp, err := c.Complete(context.Background(), cachedReq)
		if err != nil || string(resp.JSON) != `{"ok":true}` {
			t.Fatalf("resp = %+v, err = %v", resp, err)
		}
	}
	if len(calls) != 3 || StructuredMode(c) != "auto_tool" {
		t.Errorf("calls = %d, want 3 (the rejection is remembered); mode = %s", len(calls), StructuredMode(c))
	}
	if sys, _ := calls[2]["system"].(string); !strings.HasPrefix(sys, "sys\n") || !strings.Contains(sys, "`result` tool") {
		t.Errorf("system = %q", calls[2]["system"])
	}
}

func TestAnthropicCachePrefix(t *testing.T) {
	var content any
	srv := capture(t, 200, `{"content":[{"type":"tool_use","name":"result","input":{"ok":true}}]}`, func(_ *http.Request, body map[string]any) {
		content = body["messages"].([]any)[0].(map[string]any)["content"]
	})
	c, err := New(ModelConfig{Provider: "anthropic", Model: "claude-x", APIKey: "k", BaseURL: srv.URL}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	send := func(m Message) string {
		if _, err := c.Complete(context.Background(), Request{Messages: []Message{m}, Schema: testSchema}); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(content)
		return string(b)
	}
	if got, want := send(cachedReq.Messages[0]), `[{"cache_control":{"type":"ephemeral"},"text":"shared header, ","type":"text"},{"text":"batch 1","type":"text"}]`; got != want {
		t.Errorf("content = %s\nwant %s", got, want)
	}
	// Not a prefix of the content: send the text whole, uncached.
	if got := send(Message{Role: User, Content: "hi", CachePrefix: "other"}); got != `"hi"` {
		t.Errorf("content = %s", got)
	}
}

func TestBedrockCachePoint(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDTEST")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_CONFIG_FILE", "/dev/null")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")
	for _, tc := range []struct {
		model  string
		reject bool
		want   []bool // per call: was a cache point sent?
	}{
		{"us.anthropic.claude-x", false, []bool{true, true}},
		{"us.anthropic.claude-x", true, []bool{true, false, false}},
		{"vendor.model-x", false, []bool{false, false}},
	} {
		var got []bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			cached := strings.Contains(string(b), `[{"text":"shared header, "},{"cachePoint":{"type":"default"}},{"text":"batch 1"}]`)
			got = append(got, cached)
			w.Header().Set("Content-Type", "application/json")
			if cached && tc.reject {
				w.Header().Set("X-Amzn-ErrorType", "ValidationException")
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"message":"This model does not support prompt caching."}`)
				return
			}
			_, _ = io.WriteString(w, `{"output":{"message":{"role":"assistant","content":[{"text":"{\"ok\": true}"}]}},"stopReason":"end_turn"}`)
		}))
		c, err := New(ModelConfig{Provider: "bedrock", Model: tc.model, Region: "us-east-1", BaseURL: srv.URL, MaxRetries: -1}, quiet)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := c.Complete(context.Background(), cachedReq); err != nil {
				t.Fatal(err)
			}
		}
		srv.Close()
		if len(got) != len(tc.want) {
			t.Fatalf("%s reject=%v: cache points %v, want %v", tc.model, tc.reject, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s reject=%v: cache points %v, want %v", tc.model, tc.reject, got, tc.want)
			}
		}
	}
}
