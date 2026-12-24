package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/divmora/code-review-bot/pkg/vcs"
)

// The whole way of a reply with --auto on one commit: a wrong reply is
// answered once, a right one clears the finding and closes the thread, and
// a fix pushed later closes the thread of a finding.
func TestReplyWithoutPush(t *testing.T) {
	right, found := false, true
	calls := map[string]int{}
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sys, kind := body.Messages[0].Content, "other"
		content := `{"summary":"s","cohorts":[],"effort":1,"scores":{"quality":95,"security":95,"maintainability":95},"verdicts":[],"missed":[]}`
		switch {
		case strings.Contains(sys, "senior software engineer doing a code review"):
			kind, content = "review", `{"files":[],"comments":[]}`
			if found {
				content = `{"files":[{"path":"app.go","summary":"A."}],"comments":[{"path":"app.go","start_line":4,"end_line":4,"severity":"major","category":"bug","title":"panic in library code","body":"x","confidence":0.9}]}`
			}
		case strings.Contains(sys, "commented on a pull request and people replied"):
			kind = "reply"
			content = fmt.Sprintf(`{"checks":[{"id":1,"right":%v,"evidence":"// trailing","reason":"because of the code","confidence":0.95}]}`, right)
		}
		calls[kind]++
		b, _ := json.Marshal(content)
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%s},"finish_reason":"stop"}],"usage":{}}`, b)
	}))
	defer llmSrv.Close()

	gh := &fakeGitHub{head: "head1"}
	base := gh.handler(t)
	type msg struct{ login, body string }
	var thread []msg
	resolved := false
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/repos/o/r/pulls/7/comments" && len(gh.inline) > 0:
			line := func(id, to int, login, body string) string {
				b, _ := json.Marshal(body)
				return fmt.Sprintf(`{"id":%d,"in_reply_to_id":%d,"path":"app.go","line":4,"body":%s,"user":{"login":%q,"type":"User"}}`, id, to, b, login)
			}
			items := []string{line(5, 0, "review-bot", gh.inline[0])}
			for i, m := range thread {
				items = append(items, line(6+i, 5, m.login, m.body))
			}
			_, _ = io.WriteString(w, "["+strings.Join(items, ",")+"]")
		case r.URL.Path == "/repos/o/r/pulls/7/comments/5/replies":
			var b struct{ Body string }
			_ = json.NewDecoder(r.Body).Decode(&b)
			thread = append(thread, msg{"review-bot", b.Body})
			_, _ = io.WriteString(w, `{}`)
		case gh.head == "head2" && r.URL.Path == "/repos/o/r/pulls/7/files":
			b, _ := json.Marshal("@@ -1,3 +1,5 @@\n package app\n \n-func A() {}\n+func A() error {\n+\treturn errTodo\n+}\n")
			_, _ = fmt.Fprintf(w, `[{"filename":"app.go","status":"modified","patch":%s,"changes":4}]`, b)
		case r.URL.Path == "/repos/o/r/contents/app.go" && r.URL.Query().Get("ref") == "head2":
			_, _ = io.WriteString(w, "package app\n\nfunc A() error {\n\treturn errTodo\n}\n")
		case r.URL.Path == "/graphql":
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "mutation") {
				resolved = true
			}
			_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"id":"T","isResolved":false,"comments":{"nodes":[{"databaseId":5}]}}]}}}}}`)
		default:
			base.ServeHTTP(w, r)
		}
	}))
	defer ghSrv.Close()
	r := newRunner(t, llmSrv.URL)
	client := vcs.NewGitHub(ghSrv.URL, vcs.StaticToken("t"))
	ref := vcs.Ref{Platform: vcs.GitHub, Host: "github.com", Repo: "o/r", Number: 7}
	step := func(name string, post bool, replyCalls, open, answers int, skipped, closed bool) *Outcome {
		t.Helper()
		clear(calls)
		out, err := r.Review(context.Background(), client, ref, Options{Auto: true, Post: post})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		n := 0
		for _, m := range thread {
			if m.login == "review-bot" {
				n++
			}
		}
		if calls["reply"] != replyCalls || len(out.Unresolved) != open || n != answers || (out.SkipReason != "") != skipped || resolved != closed {
			t.Errorf("%s: calls %v, open %d, answers %d, skip %q, closed %v", name, calls, len(out.Unresolved), n, out.SkipReason, resolved)
		}
		return out
	}
	step("first review", true, 0, 1, 0, false, false)
	step("nothing new", true, 0, 1, 0, true, false)
	thread = append(thread, msg{"dev", "this is caught by the caller"})
	step("dry run", false, 0, 1, 0, true, false)
	step("wrong reply", true, 1, 1, 1, true, false)
	if calls["review"] != 0 {
		t.Errorf("the code was reviewed again: %v", calls)
	}
	step("answered already", true, 0, 1, 1, true, false)
	thread = append(thread, msg{"dev", "look at the trailing comment"})
	right = true
	out := step("right reply", true, 1, 0, 2, false, true)
	if calls["review"] != 0 || out.Result.Scores == nil || out.Result.Scores.Quality != 95 || !strings.Contains(gh.summary, "- Cleared: panic in library code") {
		t.Errorf("calls %v, scores %+v, summary:\n%s", calls, out.Result.Scores, gh.summary)
	}
	step("cleared stays cleared", true, 0, 0, 2, true, true)

	// The same problem, fixed by a push.
	thread, resolved, gh.summary, gh.inline = nil, false, "", nil
	step("reviewed from scratch", true, 0, 1, 0, false, false)
	gh.head, gh.compare, found = "head2", []string{"app.go"}, false
	step("fixed by a push", true, 0, 0, 1, false, true)
	if len(thread) != 1 || !strings.Contains(thread[0].body, "no longer finds the problem") {
		t.Errorf("thread = %+v", thread)
	}
}
