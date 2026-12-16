package vcs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPRStateGitLab(t *testing.T) {
	for in, want := range map[string]string{"opened": StateOpen, "locked": StateOpen, "closed": StateClosed, "merged": StateMerged} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"title":"t","state":"`+in+`","sha":"abc","diff_refs":{"base_sha":"b","head_sha":"abc","start_sha":"b"}}`)
		}))
		pr, err := NewGitLab(srv.URL, "t", false).GetPR(context.Background(), Ref{Platform: GitLab, Host: "h", Repo: "g/p", Number: 1})
		srv.Close()
		if err != nil || pr.State != want {
			t.Errorf("gitlab %s: got %q %v, want %q", in, pr.State, err, want)
		}
	}
}

func TestPRStateBitbucket(t *testing.T) {
	for in, want := range map[string]string{"OPEN": StateOpen, "MERGED": StateMerged, "DECLINED": StateClosed, "SUPERSEDED": StateClosed} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/commit/") {
				_, _ = io.WriteString(w, `{"hash":"0123456789abcdef0123456789abcdef01234567"}`)
				return
			}
			_, _ = io.WriteString(w, `{"title":"t","state":"`+in+`","source":{"branch":{"name":"f"},"commit":{"hash":"0123456"}},"destination":{"branch":{"name":"main"},"commit":{"hash":"0123456"}}}`)
		}))
		pr, err := NewBitbucket(srv.URL, BitbucketAuth{Token: "t"}).GetPR(context.Background(), Ref{Platform: Bitbucket, Host: "bitbucket.org", Repo: "ws/r", Number: 1})
		srv.Close()
		if err != nil || pr.State != want {
			t.Errorf("bitbucket %s: got %+v %v, want %q", in, pr, err, want)
		}
	}
}

func TestLocalClientRejectsSymlinkEscapeAndBadBase(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("topsecret"), 0o600); err != nil {
		t.Fatal(err)
	}
	lc := &LocalClient{Dir: dir, Base: "--exec=evil"}
	if _, err := lc.GetPR(context.Background(), Ref{Platform: Local}); err == nil {
		t.Error("flag-like --base must be rejected")
	}
	lc.Base = ""
	if err := os.Symlink(outside, filepath.Join(dir, "leak.txt")); err == nil {
		if _, err := lc.FileContent(context.Background(), &PR{}, "leak.txt", ""); err == nil {
			t.Error("FileContent must reject symlinks escaping the repository")
		}
	}
	// .git/config can hold a CI token: not readable, directly or through a link.
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(filepath.Join(".git", "config"), filepath.Join(dir, "notes.txt"))
	_ = os.Symlink(".git", filepath.Join(dir, "docs"))
	for _, p := range []string{".git/config", ".GIT/config", "notes.txt", "docs/config"} {
		if b, err := lc.FileContent(context.Background(), nil, p, ""); err == nil {
			t.Errorf("read %s: %q", p, b)
		}
	}
}

func TestLocalFilesWithSpaces(t *testing.T) {
	dir := t.TempDir()
	lc := &LocalClient{Dir: dir}
	ctx := context.Background()
	if _, err := lc.git(ctx, "init", "-q"); err != nil {
		t.Skip("git: ", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my ünit.py"), []byte("x = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := lc.Files(ctx, &PR{HeadSHA: ""})
	if err != nil || len(files) != 1 || files[0].Path != "my ünit.py" {
		t.Errorf("files = %+v %v", files, err)
	}
}
