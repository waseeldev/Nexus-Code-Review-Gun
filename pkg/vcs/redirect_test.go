package vcs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Issue #23: a redirect to another host must not carry the token there.
func TestRedirectsStayOnTheHost(t *testing.T) {
	var leaked atomic.Value
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("PRIVATE-TOKEN") + r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"username":"x"}`))
	}))
	defer evil.Close()
	// 127.0.0.1 and localhost are different hosts to the redirect rule.
	evilURL := strings.Replace(evil.URL, "127.0.0.1", "localhost", 1)
	gl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/moved" {
			_, _ = w.Write([]byte(`{"username":"gitlab-bot"}`))
			return
		}
		if r.URL.Path == "/api/v4/user" && r.URL.Query().Get("same") == "1" {
			http.Redirect(w, r, "/api/v4/moved", http.StatusFound)
			return
		}
		http.Redirect(w, r, evilURL+"/collect", http.StatusFound)
	}))
	defer gl.Close()

	c := NewGitLab(gl.URL, "glpat-secret", false)
	_, err := c.CurrentUser(context.Background())
	if err == nil || !strings.Contains(err.Error(), "another host") {
		t.Errorf("a redirect to another host is refused: %v", err)
	}
	if v, _ := leaked.Load().(string); v != "" {
		t.Errorf("the token reached the other host: %q", v)
	}
	var v struct {
		Username string `json:"username"`
	}
	if _, err := c.r.do(context.Background(), "GET", "/user?same=1", nil, &v); err != nil || v.Username != "gitlab-bot" {
		t.Errorf("a redirect on the same host still works: %v %+v", err, v)
	}
}

func TestSameHostRedirects(t *testing.T) {
	req := func(u string) *http.Request { r, _ := http.NewRequest("GET", u, nil); return r }
	from := []*http.Request{req("https://gitlab.example.com/api/v4/x")}
	for u, ok := range map[string]bool{
		"https://gitlab.example.com/api/v4/y": true,
		"https://GITLAB.example.com/api/v4/y": true,
		"https://evil.example/api/v4/y":       false,
		"http://gitlab.example.com/api/v4/y":  false,
	} {
		if err := sameHostRedirects(req(u), from); (err == nil) != ok {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestPaginationLinksStayOnBaseHost(t *testing.T) {
	var leaked atomic.Value
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`[]`))
	}))
	defer evil.Close()
	evilURL := strings.Replace(evil.URL, "127.0.0.1", "localhost", 1)

	var pages []string
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/files") {
			pages = append(pages, r.URL.RequestURI())
			if r.URL.Query().Get("page") == "" {
				w.Header().Set("Link", `<`+evilURL+`/steal?per_page=100&page=2>; rel="next"`)
			}
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer gh.Close()
	c := NewGitHub(gh.URL, StaticToken("ghp-secret"))
	// A server behind a proxy may name another host: page 2 is still read, from the configured host.
	if _, err := c.Files(context.Background(), &PR{Ref: Ref{Platform: GitHub, Repo: "o/r", Number: 1}}); err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[1] != "/repos/o/r/pulls/1/files?per_page=100&page=2" {
		t.Errorf("pages = %q", pages)
	}
	// Bitbucket's "next" links are full URLs and may not leave the host.
	if _, err := c.r.do(context.Background(), "GET", evilURL+"/steal", nil, nil); err == nil || !strings.Contains(err.Error(), "another host") {
		t.Errorf("a request to another host is refused: %v", err)
	}
	if v, _ := leaked.Load().(string); v != "" {
		t.Errorf("token leaked via pagination Link: %q", v)
	}
	if err := sameBaseOrigin("https://api.github.com", "http://api.github.com/next"); err == nil {
		t.Error("https to http downgrade in pagination should fail")
	}
}

// A cut-off list of changed files must not pass for the whole one: the
// caller then reviews everything.
func TestChangedPathsCutOff(t *testing.T) {
	n := 300
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/repository/compare") {
			_, _ = w.Write([]byte(`{"compare_timeout":true,"diffs":[{"new_path":"a"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"files":[` + strings.TrimSuffix(strings.Repeat(`{"filename":"a"},`, n), ",") + `]}`))
	}))
	defer srv.Close()
	pr := &PR{Ref: Ref{Repo: "o/r", Number: 1}}
	gh := NewGitHub(srv.URL, StaticToken("t"))
	if _, err := gh.ChangedPaths(context.Background(), pr, "a", "b"); err == nil {
		t.Error("GitHub: 300 files is its limit")
	}
	n = 299
	if got, err := gh.ChangedPaths(context.Background(), pr, "a", "b"); err != nil || len(got) != 299 {
		t.Errorf("GitHub below the limit: %d %v", len(got), err)
	}
	if _, err := NewGitLab(srv.URL, "t", false).ChangedPaths(context.Background(), pr, "a", "b"); err == nil {
		t.Error("GitLab: a compare that timed out")
	}
}
