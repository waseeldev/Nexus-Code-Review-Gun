package review

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/divmora/code-review-bot/internal/llm"
)

// LLMCall is one model call of a review run, kept in the result JSON so
// operators can see why a step failed or came back short (issue #67).
type LLMCall struct {
	Step         string `json:"step"` // "review batch 2", "verification", "walkthrough", ...
	Model        string `json:"model"`
	StopReason   string `json:"stop_reason,omitempty"`
	InputTokens  int    `json:"input_tokens,omitempty"`
	OutputTokens int    `json:"output_tokens,omitempty"`
	// TruncatedRetries counts retries with a higher max_tokens after the
	// answer was cut off at the output limit.
	TruncatedRetries int    `json:"truncated_retries,omitempty"`
	Error            string `json:"error,omitempty"`
}

// callLog collects the calls and truncation notes of one Run.
type callLog struct {
	mu        sync.Mutex
	calls     []LLMCall
	truncated []string
}

type callLogKey struct{}

func withCallLog(ctx context.Context, l *callLog) context.Context {
	return context.WithValue(ctx, callLogKey{}, l)
}

func callLogFrom(ctx context.Context) *callLog {
	l, _ := ctx.Value(callLogKey{}).(*callLog)
	return l
}

func (l *callLog) note(s string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.truncated = append(l.truncated, s)
	l.mu.Unlock()
}

// complete calls c and records the call (and any truncation) in the
// run's call log, when there is one. Every prompt goes through here, so
// this is where credentials are taken out of it.
func complete(ctx context.Context, c llm.Client, step string, req llm.Request) (*llm.Response, error) {
	req.System = maskSecrets(req.System)
	req.Messages = slices.Clone(req.Messages)
	for i := range req.Messages {
		req.Messages[i].Content = maskSecrets(req.Messages[i].Content)
		req.Messages[i].CachePrefix = maskSecrets(req.Messages[i].CachePrefix)
	}
	resp, err := c.Complete(ctx, req)
	l := callLogFrom(ctx)
	if l == nil || errors.Is(err, context.Canceled) {
		return resp, err
	}
	call := LLMCall{Step: step, Model: c.Name()}
	var note string
	if err != nil {
		call.Error = err.Error()
		var te *llm.TruncatedError
		if errors.As(err, &te) {
			call.Model, call.StopReason, call.OutputTokens, call.TruncatedRetries = te.Model, te.StopReason, te.OutputTokens, te.Retries
			note = fmt.Sprintf("%s: output cut off at max_tokens (%d) on %s", step, te.MaxTokens, te.Model)
			if te.Retries > 0 {
				note += fmt.Sprintf(" after %s with a higher limit", plural(te.Retries, "retry", "retries"))
			}
		}
	}
	if resp != nil {
		if resp.Model != "" {
			call.Model = resp.Model
		}
		call.StopReason, call.TruncatedRetries = resp.StopReason, resp.TruncatedRetries
		call.InputTokens, call.OutputTokens = resp.Usage.InputTokens, resp.Usage.OutputTokens
		switch {
		case llm.IsTruncation(resp.StopReason):
			note = fmt.Sprintf("%s: answer cut off at max_tokens on %s", step, call.Model)
		case resp.TruncatedRetries > 0:
			note = fmt.Sprintf("%s: output reached max_tokens; answered after %s with a higher limit", step, plural(resp.TruncatedRetries, "retry", "retries"))
		}
	}
	l.mu.Lock()
	l.calls = append(l.calls, call)
	if note != "" {
		l.truncated = append(l.truncated, note)
	}
	l.mu.Unlock()
	return resp, err
}

// warmCache reports whether n calls that share the start of their prompt
// should cache it. Calls in flight together cannot read each other's cache,
// so the first one then runs alone; that is only worth the wait when the
// calls do not fit in one parallel round anyway.
func (e *Engine) warmCache(n int) bool { return n > max(e.Limits.Concurrency, 1) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
