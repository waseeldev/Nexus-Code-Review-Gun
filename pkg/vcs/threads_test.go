package vcs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// The bot reads its own answers back: which replies are new since, that it
// cleared a finding, and that it closed one as fixed (then it is forgotten).
func TestThreadAnswersAreReadBack(t *testing.T) {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	type note struct {
		bot  bool
		body string
	}
	threads := []struct {
		fp    string
		notes []note
		gone  bool
		fresh int
		clear bool
	}{
		{fp: "a1", notes: []note{{false, "wrong because x"}, {true, "stays " + ThreadTag("a1", ThreadKept)}, {false, "but look at y"}}, fresh: 1},
		{fp: "a2", notes: []note{{false, "wrong because x"}, {true, "right " + ThreadTag("a2", ThreadCleared)}}, clear: true},
		{fp: "a3", notes: []note{{true, "gone " + ThreadTag("a3", ThreadFixed)}}, gone: true},
		// Neither a person's marker nor another thread's counts.
		{fp: "a4", notes: []note{{false, "x " + ThreadTag("a4", ThreadCleared)}, {true, "x " + ThreadTag("a1", ThreadFixed)}}, fresh: 1},
	}
	var gl, gh, bb []string
	id := 0
	for _, th := range threads {
		first := "**Bug " + th.fp + "**\n\n" + FingerprintTag(th.fp)
		id++
		root := strconv.Itoa(id)
		pos := `,"position":{"new_path":"a.go","new_line":7}`
		notes := []string{`{"id":` + root + `,"author":{"id":42},"resolved":true,"body":` + q(first) + pos + `}`}
		gh = append(gh, `{"id":`+root+`,"path":"a.go","line":7,"body":`+q(first)+`,"user":{"login":"bot","type":"User"}}`)
		bb = append(bb, `{"id":`+root+`,"user":{"uuid":"me"},"content":{"raw":`+q(toBitbucketMarkdown(first))+`},"inline":{"path":"a.go","to":7}}`)
		for _, n := range th.notes {
			id++
			who, login := "7", "dev"
			uuid := "dev"
			if n.bot {
				who, login, uuid = "42", "bot", "me"
			}
			notes = append(notes, `{"id":`+strconv.Itoa(id)+`,"author":{"id":`+who+`},"body":`+q(n.body)+pos+`}`)
			gh = append(gh, `{"id":`+strconv.Itoa(id)+`,"in_reply_to_id":`+root+`,"path":"a.go","line":7,"body":`+q(n.body)+`,"user":{"login":"`+login+`","type":"User"}}`)
			bb = append(bb, `{"id":`+strconv.Itoa(id)+`,"parent":{"id":`+root+`},"user":{"uuid":"`+uuid+`"},"content":{"raw":`+q(toBitbucketMarkdown(n.body))+`},"inline":{"path":"a.go","to":7}}`)
		}
		gl = append(gl, `{"id":"d`+root+`","notes":[`+strings.Join(notes, ",")+`]}`)
	}
	serve := func(gets map[string]string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for suffix, body := range gets {
				if strings.HasSuffix(r.URL.Path, suffix) {
					_, _ = io.WriteString(w, body)
					return
				}
			}
			_, _ = io.WriteString(w, `[]`)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	pr := &PR{Ref: Ref{Repo: "o/r", Number: 1}}
	for name, c := range map[string]Client{
		"gitlab":    NewGitLab(serve(map[string]string{"/user": `{"id":42}`, "/discussions": "[" + strings.Join(gl, ",") + "]"}), "t", false),
		"github":    NewGitHub(serve(map[string]string{"/user": `{"login":"bot","type":"User"}`, "/pulls/1/comments": "[" + strings.Join(gh, ",") + "]"}), StaticToken("t")),
		"bitbucket": NewBitbucket(serve(map[string]string{"/user": `{"uuid":"me"}`, "/comments": `{"values":[` + strings.Join(bb, ",") + `]}`}), BitbucketAuth{Token: "t"}),
	} {
		st, err := c.BotState(context.Background(), pr)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(st.Comments) != 3 {
			t.Fatalf("%s: comments %+v", name, st.Comments)
		}
		i := 0
		for _, th := range threads {
			if st.Fingerprints[th.fp] == th.gone {
				t.Errorf("%s: %s known = %v", name, th.fp, !th.gone)
			}
			if th.gone {
				continue
			}
			pc := st.Comments[i]
			i++
			if pc.Fingerprint != th.fp || pc.NewReplies != th.fresh || pc.Cleared != th.clear || pc.Thread == "" {
				t.Errorf("%s: %s: %+v", name, th.fp, pc)
			}
			// Closed by the bot isn't dismissed by a person (GitLab says).
			if name == "gitlab" && pc.Resolved == th.clear {
				t.Errorf("%s: %s: resolved = %v", name, th.fp, pc.Resolved)
			}
		}
	}
}

// What each host is sent to answer, close and reopen a thread.
func TestThreadRequests(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.EscapedPath()+" "+string(b))
		if strings.Contains(string(b), "reviewThreads") {
			_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"id":"T9","isResolved":false,"comments":{"nodes":[{"databaseId":5}]}}]}}}}}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	pr, ctx := &PR{Ref: Ref{Repo: "o/r", Number: 1}}, context.Background()
	for name, tc := range map[string]struct {
		c              ThreadClient
		reply, resolve []string
	}{
		"gitlab":    {NewGitLab(srv.URL, "t", false), []string{"POST ", "/merge_requests/1/discussions/5/notes ", `"body":"hi`}, []string{"PUT ", "/merge_requests/1/discussions/5 ", `{"resolved":true}`}},
		"github":    {NewGitHub(srv.URL, StaticToken("t")), []string{"POST ", "/repos/o/r/pulls/1/comments/5/replies ", `"body":"hi`}, []string{"POST ", "/graphql ", "resolveReviewThread", `"id":"T9"`}},
		"bitbucket": {NewBitbucket(srv.URL, BitbucketAuth{Token: "t"}), []string{"POST ", "/pullrequests/1/comments ", `"parent":{"id":5}`, `"raw":"hi`}, []string{"POST ", "/pullrequests/1/comments/5/resolve "}},
	} {
		check := func(what string, err error, want []string) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %s: %v", name, what, err)
			}
			for _, w := range want {
				if last := got[len(got)-1]; !strings.Contains(last, w) {
					t.Errorf("%s: %s: %q has no %q", name, what, last, w)
				}
			}
		}
		check("reply", tc.c.ReplyToThread(ctx, pr, "5", "hi"), tc.reply)
		check("resolve", tc.c.ResolveThread(ctx, pr, "5", true), tc.resolve)
	}
	// A GraphQL error comes with status 200.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "reviewThreads") {
			_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"id":"T9","isResolved":true,"comments":{"nodes":[{"databaseId":5}]}}]}}}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"errors":[{"message":"not allowed"}]}`)
	}))
	defer srv2.Close()
	if err := NewGitHub(srv2.URL, StaticToken("t")).ResolveThread(ctx, pr, "5", false); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("graphql error: %v", err)
	}
}
