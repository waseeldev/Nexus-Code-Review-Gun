package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/divmora/code-review-bot/internal/app"
	"github.com/divmora/code-review-bot/internal/review"
)

func TestRefFromCIBitbucketPipelines(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("CI_MERGE_REQUEST_IID", "")
	t.Setenv("BITBUCKET_PR_ID", "42")
	t.Setenv("BITBUCKET_WORKSPACE", "acme")
	t.Setenv("BITBUCKET_REPO_SLUG", "web")
	ref, ok := refFromCI()
	if !ok || ref.Platform != "bitbucket" || ref.Repo != "acme/web" || ref.Number != 42 {
		t.Fatalf("ref = %+v %v", ref, ok)
	}
	t.Setenv("BITBUCKET_PR_ID", "") // branch pipelines have no PR
	if _, ok := refFromCI(); ok {
		t.Error("no PR outside pull-request pipelines")
	}
}

func TestLogOutputFollowsResultMarker(t *testing.T) {
	t.Setenv("CODEREVIEW_RESULT_MARKER", "")
	if logOutput() != os.Stderr {
		t.Error("logs go to stderr by default")
	}
	// The console's Kubernetes executor sets the marker and reads pod logs,
	// which merge both streams: logs must share stdout with the result.
	t.Setenv("CODEREVIEW_RESULT_MARKER", "@@CODEREVIEW-RESULT-x@@")
	if logOutput() != os.Stdout {
		t.Error("with a result marker, logs go to stdout")
	}
}

// A codereview.yaml that git tracks may come from the PR: review and ask
// must not load it as the operator's config.
func TestCommandsIgnoreTrackedConfig(t *testing.T) {
	for _, k := range []string{"CI", "GITHUB_ACTIONS", "GITLAB_CI", "CI_MERGE_REQUEST_IID", "BITBUCKET_PR_ID", "BITBUCKET_BUILD_NUMBER",
		"CODEREVIEW_CONFIG", "CODEREVIEW_CONFIG_YAML", "CODEREVIEW_ALLOW_CWD_CONFIG"} {
		t.Setenv(k, "")
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile("codereview.yaml", []byte("model: [broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Both fail right after the config is read, so nothing goes over the network.
	run := map[string]func() error{
		"review": func() error {
			return cmdReview(context.Background(), []string{"https://github.com/o/r/pull/1", "--approve"})
		},
		"ask": func() error { return cmdAsk(context.Background(), []string{"not-a-pr", "why?"}) },
	}
	for name, f := range run {
		if err := f(); err == nil || !strings.Contains(err.Error(), "codereview.yaml") {
			t.Errorf("%s: an untracked config is the operator's and is read: %v", name, err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "codereview.yaml"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	for name, f := range run {
		if err := f(); err == nil || strings.Contains(err.Error(), "codereview.yaml") {
			t.Errorf("%s: the tracked config was read: %v", name, err)
		}
	}
}

func TestMinScoreExit(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	good, low := &review.Scores{Quality: 80, Security: 95, Maintainability: 88}, &review.Scores{Quality: 95, Security: 79, Maintainability: 88}
	ran := []string{"a.go"}
	for name, c := range map[string]struct {
		out  app.Outcome
		min  int
		want string // "" passes, "3" blocks, "error" can't decide
	}{
		"exactly the minimum":             {app.Outcome{Result: &review.Result{Reviewed: ran, Scores: good}}, 80, ""},
		"one score below":                 {app.Outcome{Result: &review.Result{Reviewed: ran, Scores: low}}, 80, "3"},
		"gate off":                        {app.Outcome{Result: &review.Result{Reviewed: ran, Scores: low}}, 0, ""},
		"no scores, old ones don't count": {app.Outcome{Result: &review.Result{Reviewed: ran}, PrevScores: good}, 80, "error"},
		"too large":                       {app.Outcome{Result: &review.Result{TooLarge: true}}, 80, "error"},
		"partly reviewed":                 {app.Outcome{Result: &review.Result{Reviewed: ran, Scores: good, Incomplete: true}}, 80, "error"},
		"same commit again":               {app.Outcome{SkipReason: "already reviewed", PrevScores: low}, 80, "3"},
		"nothing new, last score low":     {app.Outcome{Result: &review.Result{}, PrevScores: low}, 80, "3"},
		"nothing to review":               {app.Outcome{Result: &review.Result{}}, 80, ""},
	} {
		got := ""
		if err := minScoreExit(&c.out, c.min, log); err == exitCode(3) {
			got = "3"
		} else if err != nil {
			got = "error"
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestFailOnExit(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	open := []review.Finding{{Severity: review.Major}}
	for failOn, want := range map[string]error{"": nil, "none": nil, "critical": nil, "major": exitCode(3), "minor": exitCode(3)} {
		// Skipped (already reviewed) runs have no Result.
		if err := failOnExit(&app.Outcome{FailOn: failOn, Unresolved: open}, log); err != want {
			t.Errorf("fail_on %q: %v, want %v", failOn, err, want)
		}
	}
}
