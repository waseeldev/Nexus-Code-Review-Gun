package review

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/divmora/code-review-bot/internal/llm"
	"github.com/divmora/code-review-bot/pkg/diff"
	"github.com/divmora/code-review-bot/pkg/vcs"
)

// With more calls than fit in one parallel round, the shared start is
// cached and the first call finishes before the others start.
func TestPromptCachePrefix(t *testing.T) {
	for _, tc := range []struct {
		files int
		cache bool
	}{{2, false}, {4, true}} { // limits() runs 2 calls at a time
		var mu sync.Mutex
		started := map[string]int{}
		var reqs []llm.Request
		// call records a request; the first of each kind waits to see whether others start.
		call := func(kind string, req llm.Request) {
			mu.Lock()
			started[kind]++
			first := started[kind] == 1
			reqs = append(reqs, req)
			mu.Unlock()
			if !first || !tc.cache {
				return
			}
			time.Sleep(30 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if started[kind] != 1 {
				t.Errorf("%s: %d calls started before the first one filled the cache", kind, started[kind])
			}
		}
		fake := &scripted{review: func(req llm.Request) (string, error) {
			call("review", req)
			for i := range tc.files {
				if strings.Contains(req.Messages[0].Content, fmt.Sprintf(`<file path="f%d.go"`, i)) {
					return fmt.Sprintf(`{"files":[],"comments":[{"path":"f%d.go","start_line":1,"end_line":1,"severity":"major","category":"bug","title":"bug in f%d","body":"x","confidence":0.9}]}`, i, i), nil
				}
			}
			return `{"files":[],"comments":[]}`, nil
		}}
		client := &verifyRecorder{scripted: fake, onVerify: func(req llm.Request) string {
			call("verify", req)
			return `{"verdicts":[],"missed":[]}`
		}}
		var files []diff.File
		for i := range tc.files {
			h, _ := diff.ParsePatch("@@ -1 +1 @@\n-a\n+" + strings.Repeat("x", 300))
			p := fmt.Sprintf("f%d.go", i)
			files = append(files, diff.File{Path: p, OldPath: p, Status: diff.Modified, Hunks: h})
		}
		lim := limits()
		lim.BatchTokens = 160 // one file per batch
		e := &Engine{LLM: client, Limits: lim, Logger: quiet, FindingsOnly: true}
		if _, err := e.Run(context.Background(), Input{PR: &vcs.PR{Title: "Add x"}, Files: files, Repo: defaults()}); err != nil {
			t.Fatal(err)
		}
		if started["review"] != tc.files || started["verify"] != tc.files {
			t.Fatalf("calls = %v, want %d of each", started, tc.files)
		}
		prefixes := map[string]bool{}
		for _, r := range reqs {
			m := r.Messages[0]
			prefixes[m.CachePrefix] = true
			if !strings.HasPrefix(m.Content, m.CachePrefix) || (m.CachePrefix != "") != tc.cache {
				t.Errorf("%d files: cache prefix = %q", tc.files, m.CachePrefix)
			}
		}
		if len(prefixes) > 2 {
			t.Errorf("want one prefix for reviews and one for verification, got %d", len(prefixes))
		}
	}
}
