package vcs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// People's replies are kept with the bot comment they answer, and a comment
// on a deleted file goes on, and is read back from, the old side.
func TestRepliesAndDeletedFileComments(t *testing.T) {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	bot := "**Handler removed**\n\n" + FingerprintTag("abc1")
	var posted map[string]any
	serve := func(gets map[string]string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "POST" {
				posted = nil
				_ = json.NewDecoder(r.Body).Decode(&posted)
				_, _ = io.WriteString(w, `{"id":1}`)
				return
			}
			for suffix, body := range gets {
				if strings.HasSuffix(r.URL.Path, suffix) {
					_, _ = io.WriteString(w, body)
					return
				}
			}
			_, _ = io.WriteString(w, `[]`)
		}))
	}
	gl := serve(map[string]string{
		"/user": `{"id":42}`,
		"/discussions": `[{"notes":[
			{"id":1,"author":{"id":42},"body":` + q(bot) + `,"position":{"new_path":"gone.go","new_line":null,"old_line":7}},
			{"id":2,"author":{"id":7},"body":"nothing calls it"},
			{"id":3,"author":{"id":7},"system":true,"body":"resolved this"},
			{"id":4,"author":{"id":42},"body":"bot answer"}]},
			{"notes":[{"id":5,"author":{"id":7},"body":"another thread"}]}]`,
	})
	defer gl.Close()
	gh := serve(map[string]string{
		"/user": `{"login":"bot","type":"User"}`,
		"/pulls/1/comments": `[{"id":1,"path":"gone.go","line":7,"side":"LEFT","body":` + q(bot) + `,"user":{"login":"bot","type":"User"}},
			{"id":2,"in_reply_to_id":1,"path":"gone.go","line":7,"body":"nothing calls it","user":{"login":"dev","type":"User"}},
			{"id":3,"in_reply_to_id":1,"path":"gone.go","line":7,"body":"lint says hi","user":{"login":"lint[bot]","type":"Bot"}},
			{"id":4,"path":"gone.go","line":7,"body":"another thread","user":{"login":"dev","type":"User"}}]`,
	})
	defer gh.Close()
	bb := serve(map[string]string{
		"/user": `{"uuid":"me"}`,
		"/comments": `{"values":[{"id":1,"user":{"uuid":"me"},"content":{"raw":` + q(toBitbucketMarkdown(bot)) + `},"inline":{"path":"gone.go","from":7}},
			{"id":2,"parent":{"id":1},"user":{"uuid":"dev"},"content":{"raw":"nothing calls it"},"inline":{"path":"gone.go","from":7}},
			{"id":4,"user":{"uuid":"dev"},"content":{"raw":"another thread"}}]}`,
	})
	defer bb.Close()

	pr := &PR{Ref: Ref{Repo: "o/r", Number: 1}, HeadSHA: "h", BaseSHA: "b", StartSHA: "s"}
	for name, tc := range map[string]struct {
		c    Client
		side func() bool
	}{
		"gitlab": {NewGitLab(gl.URL, "t", false), func() bool {
			pos := posted["position"].(map[string]any)
			_, onNew := pos["new_line"]
			return pos["old_line"] == 7.0 && !onNew
		}},
		"github": {NewGitHub(gh.URL, StaticToken("t")), func() bool {
			c := posted["comments"].([]any)[0].(map[string]any)
			return c["side"] == "LEFT" && c["start_side"] == "LEFT" && c["line"] == 7.0
		}},
		"bitbucket": {NewBitbucket(bb.URL, BitbucketAuth{Token: "t"}), func() bool {
			in := posted["inline"].(map[string]any)
			_, onNew := in["to"]
			return in["from"] == 7.0 && !onNew
		}},
	} {
		st, err := tc.c.BotState(context.Background(), pr)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(st.Comments) != 1 || st.Comments[0].Line != 7 || strings.Join(st.Comments[0].Replies, "|") != "nothing calls it" {
			t.Errorf("%s: comments = %+v", name, st.Comments)
		}
		if _, err := tc.c.PostInline(context.Background(), pr, "", []Comment{{Path: "gone.go", StartLine: 5, Line: 7, OldSide: true, Body: "b"}}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !tc.side() {
			t.Errorf("%s: not posted on the old side: %v", name, posted)
		}
	}
}
