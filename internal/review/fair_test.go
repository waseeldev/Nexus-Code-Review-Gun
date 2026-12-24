package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/divmora/code-review-bot/internal/llm"
	"github.com/divmora/code-review-bot/pkg/diff"
	"github.com/divmora/code-review-bot/pkg/vcs"
)

func fileOf(t *testing.T, path string, st diff.Status, patch string) diff.File {
	t.Helper()
	h, err := diff.ParsePatch(patch)
	if err != nil {
		t.Fatal(err)
	}
	return diff.File{Path: path, OldPath: path, Status: st, Hunks: h}
}

func finding(path string, line int, sev, cat, title, body string) string {
	b, _ := json.Marshal(map[string]any{"path": path, "start_line": line, "end_line": line, "severity": sev, "category": cat, "title": title, "body": body, "confidence": 0.9})
	return string(b)
}

const goodScores = `{"summary":"s","cohorts":[],"effort":1,"scores":{"quality":95,"security":95,"maintainability":95}}`

func run(t *testing.T, fake llm.Client, in Input) *Result {
	t.Helper()
	in.Repo = defaults()
	res, err := (&Engine{LLM: fake, Limits: xfLimits(), Logger: quiet}).Run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func prompts(s *scripted, schema *llm.Schema) string {
	var b strings.Builder
	for _, r := range s.requests {
		if r.Schema == schema {
			b.WriteString(r.Messages[0].Content)
		}
	}
	return b.String()
}

func TestOldProblemsDontLowerScores(t *testing.T) {
	f := fileOf(t, "db.go", diff.Modified, "@@ -1,2 +1,2 @@\n ctx\n-\trows := db.Query(\"select \" + id)\n+\titems := db.Query(\"select \" + id)\n@@ -20 +20,2 @@\n ctx\n+\tadded()\n")
	for name, tc := range map[string]struct {
		line    int
		quote   string
		old     bool
		quality int
	}{
		"shown by the removed line": {2, `rows := db.Query("select " + id)`, true, 95},
		"no quote":                  {2, "", false, 70},
		"made-up quote":             {2, "db.Exec(everything)", false, 70},
		"a removed line elsewhere":  {21, `rows := db.Query("select " + id)`, false, 70},
	} {
		q, _ := json.Marshal(tc.quote)
		fake := &scripted{summary: goodScores, review: func(llm.Request) (string, error) {
			return `{"files":[],"comments":[` + finding("db.go", tc.line, "major", "bug", "Query built from input", "b") + `]}`, nil
		}, verify: `{"verdicts":[{"id":1,"verdict":"confirmed","reason":"r","confidence":0.9,"old_code":` + string(q) + `}],"missed":[]}`}
		res := run(t, fake, Input{Files: []diff.File{f}})
		if len(res.Findings) != 1 || res.Findings[0].Preexisting != tc.old || res.Scores.Quality != tc.quality {
			t.Errorf("%s: %+v scores %+v", name, res.Findings, res.Scores)
		}
		// fail_on still sees it, now and on the next run.
		if len(res.Unresolved()) != 1 || len(UnresolvedBefore(res.open, nil)) != 1 || res.open[0].Preexisting != tc.old {
			t.Errorf("%s: an old problem must stay known: %+v", name, res.open)
		}
	}
}

func TestDeletedFilesAreReviewed(t *testing.T) {
	gone := fileOf(t, "auth/check.go", diff.Deleted, "@@ -1,3 +0,0 @@\n-package auth\n-\n-func CheckOwner(id string) error { return deny(id) }\n")
	cut := fileOf(t, "b.go", diff.Modified, "@@ -1,3 +1,2 @@\n a\n-\tcheck()\n b\n")
	repo := MapSearch{"api/user.go": []byte("func Show(id string) {\n\tauth.CheckOwner(id)\n}\n")}
	fake := &scripted{summary: goodScores, review: func(llm.Request) (string, error) {
		return `{"files":[],"comments":[` + finding("auth/check.go", 3, "critical", "security", "Owner check removed", "still used") + `,` +
			finding("auth/check.go", 9, "major", "bug", "Not a line of the file", "b") + `]}`, nil
	}}
	res := run(t, fake, Input{Files: []diff.File{gone, cut}, Search: repo})
	if len(res.Reviewed) != 2 || len(res.Skipped) != 0 || len(res.Findings) != 1 || res.Findings[0].Side != SideOld || res.Findings[0].EndLine != 3 {
		t.Fatalf("reviewed %v skipped %v findings %+v", res.Reviewed, res.Skipped, res.Findings)
	}
	if c := ToComments(res.Findings, "gitlab"); !c[0].OldSide {
		t.Error("the comment goes on the old side")
	}
	p := prompts(fake, reviewSchema)
	if !strings.Contains(p, "    3 - | func CheckOwner") || !strings.Contains(p, `<callers symbol="CheckOwner"`) || !strings.Contains(p, "auth.CheckOwner(id)") {
		t.Errorf("the prompt shows the removed lines and who still uses them:\n%s", p)
	}

	// Removals take only the places other files leave.
	e := &Engine{Limits: limits()}
	e.Limits.MaxFiles = 2
	files := []*diff.File{&gone, {Path: "x.go", Hunks: []diff.Hunk{{Lines: []diff.Line{{Kind: diff.Add}}}}}, &cut}
	r := &Result{}
	if kept := e.limitRemovals(r, files, map[string]*diff.File{}); len(kept) != 2 || kept[0] != &gone || len(r.Skipped) != 1 || !r.Skipped[0].Unreviewed() {
		t.Errorf("kept %d, skipped %+v", len(kept), r.Skipped)
	}
}

func TestLeftoversInOtherFiles(t *testing.T) {
	repo := MapSearch{
		"a.js":       []byte("setStatus('in_progress');\nsave();\n"),
		"b.js":       []byte("if (row.status === 'pending_state') { go(); }\n"),
		"node.md":    []byte("nothing\n"),
		"old/run.js": []byte("legacyFetch(url);\n"),
	}
	f := fileOf(t, "a.js", diff.Modified, "@@ -1,2 +1,2 @@\n-setStatus('pending_state'); legacyFetch(x); save();\n+setStatus('in_progress');\n+save();\n")
	cf := (&Engine{Limits: xfLimits(), Logger: quiet}).newCrossFile(context.Background(), Input{Files: []diff.File{f}, Repo: defaults(), Search: repo}, []*diff.File{&f}, map[string]string{"a.js": string(repo["a.js"])})
	got := cf.block([]string{"a.js"}, map[string]bool{"a.js": true}, 6000)
	for _, want := range []string{`<leftovers of="pending_state" removed_in="a.js" places="1">`, `path="b.js"`, `<leftovers of="legacyFetch"`, `path="old/run.js"`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	if strings.Contains(got, `of="save"`) || strings.Contains(got, `of="setStatus"`) || cf.stats.Leftovers != 2 {
		t.Errorf("what the change still uses is no leftover (%d):\n%s", cf.stats.Leftovers, got)
	}
}

func TestRepoFacts(t *testing.T) {
	repo := MapSearch{
		"src/legacy-form.js":   []byte("x\n"),
		"src/used-form.js":     []byte("x\n"),
		"src/app.html":         []byte("<script src='used-form.js'></script>\nloadOrders()\n"),
		"db/create_orders.sql": []byte("x\n"),
		"Orders.java":          []byte("x\n"),
		"src/api.js":           []byte("x\n"), // an entry point: nothing names it, but it runs
	}
	in := Input{Search: repo, Files: []diff.File{fileOf(t, "a.js", diff.Modified, "@@ -1 +1 @@\n-x\n+newHelper()\n")}}
	got := newRepoFacts(in).block(context.Background(), []Finding{
		{Title: "ok", Body: "calls `loadOrders()` and `newHelper()`, `undefined` and `db/create_orders.sql` and `Orders.java` and `src/api.js`"},
		{Title: "bad", Body: "`validateOrder()` is skipped, `src/legacy-form.js` breaks, `src/used-form.js` too, see `2024_01_01_create_table_x`"},
	})
	want := "<for_finding id=\"2\">\nnot_found: validateOrder\nunused_file: src/legacy-form.js\n</for_finding>\n"
	if !strings.Contains(got, want) || strings.Contains(got, `id="1"`) {
		t.Errorf("facts:\n%s", got)
	}
	if newRepoFacts(Input{}).block(context.Background(), []Finding{{Body: "`validateOrder`"}}) != "" {
		t.Error("nothing to say without a search")
	}
}

// replyLLM answers reply checks; the rest is scripted.
type replyLLM struct {
	*scripted
	answer string
}

func (r *replyLLM) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	if req.Schema == replySchema {
		_, _ = r.scripted.Complete(ctx, req)
		return &llm.Response{JSON: json.RawMessage(r.answer)}, nil
	}
	return r.scripted.Complete(ctx, req)
}

func TestReplyChecks(t *testing.T) {
	changed := fileOf(t, "a.go", diff.Modified, "@@ -1 +1 @@\n-x\n+y\n")
	flagged := fileOf(t, "job.go", diff.Modified, "@@ -1,2 +1,3 @@\n package job\n+func run() { step(nil) }\n")
	check := func(right bool, evidence string, conf float64) string {
		e, _ := json.Marshal(evidence)
		return fmt.Sprintf(`{"checks":[{"id":1,"right":%v,"evidence":%s,"reason":"step handles nil","confidence":%v}]}`, right, e, conf)
	}
	const proof = "if p == nil { return }"
	for name, tc := range map[string]struct {
		reply, answer, cat string
		accepted, asked    bool
	}{
		"proved by the code":         {"`stepOnce` returns early for nil", check(true, proof, 0.9), "bug", true, true},
		"evidence from the reply":    {"`stepOnce` returns early for nil", check(true, "returns early for nil", 0.9), "bug", false, true},
		"not sure":                   {"`stepOnce` returns early for nil", check(true, proof, 0.5), "bug", false, true},
		"wrong":                      {"`stepOnce` returns early for nil", check(false, "", 0.9), "bug", false, true},
		"no reason":                  {"done", check(true, proof, 0.9), "bug", false, false},
		"never a serious security 1": {"`stepOnce` returns early for nil", check(true, proof, 0.9), "security", false, false},
	} {
		fake := &replyLLM{&scripted{summary: goodScores, review: func(llm.Request) (string, error) { return `{"files":[],"comments":[]}`, nil }}, tc.answer}
		res := run(t, fake, Input{
			Files: []diff.File{changed, flagged}, PR: &vcs.PR{HeadSHA: "new"}, OnlyPaths: map[string]bool{"a.go": true},
			PrevFindings: []PrevFinding{{Path: "job.go", End: 2, Severity: Major, Category: tc.cat, Title: "Nil step panics", Fingerprint: "f1"}},
			Existing:     []vcs.PostedComment{{Path: "job.go", Line: 2, Title: "Nil step panics", Fingerprint: "f1", Replies: []string{tc.reply}, NewReplies: 1}},
			Search:       MapSearch{"step.go": []byte("func stepOnce(p *P) {\n\t" + proof + "\n}\n")},
			Content: func(context.Context, string) ([]byte, error) {
				return []byte("package job\nfunc run() { step(nil) }\n"), nil
			},
		})
		p := prompts(fake.scripted, replySchema)
		if (p != "") != tc.asked || tc.asked && (!strings.Contains(p, proof) || !strings.Contains(p, "func run()")) {
			t.Errorf("%s: prompt %q", name, p)
		}
		open := 1
		if tc.accepted {
			open = 0
		}
		if anyAccepted(res.ReplyChecks) != tc.accepted || len(res.Unresolved()) != open || len(res.open) != open || res.Previous.Answered != 1-open || res.Previous.StillOpen != open {
			t.Errorf("%s: checks %+v, previous %+v, open %+v", name, res.ReplyChecks, res.Previous, res.open)
		}
		if s := res.Scores.Get(map[string]string{"bug": "Quality", "security": "Security"}[tc.cat]); (s == 95) != tc.accepted {
			t.Errorf("%s: score %d", name, s)
		}
		if md := SummaryMarkdown(res, SummaryOptions{}); strings.Contains(md, "- Cleared: Nil step panics") != tc.accepted {
			t.Errorf("%s: summary:\n%s", name, md)
		}
	}
}

// A reply alone moves the scores when the same commit is reviewed again.
func TestReplyMovesScoresOfTheSameCommit(t *testing.T) {
	f := fileOf(t, "job.go", diff.Modified, "@@ -1 +1,2 @@\n package job\n+func run() { step(nil) }\n")
	fake := &replyLLM{&scripted{summary: goodScores, review: func(llm.Request) (string, error) {
		return `{"files":[],"comments":[` + finding("job.go", 2, "major", "bug", "Nil step panics", "b") + `]}`, nil
	}}, `{"checks":[{"id":1,"right":true,"evidence":"func run() { step(nil) }","reason":"r","confidence":1}]}`}
	in := Input{Files: []diff.File{f}, PR: &vcs.PR{HeadSHA: "same"}, PrevScores: &Scores{Quality: 60, Security: 95, Maintainability: 95}, PrevScoresSHA: "same",
		PrevFindings: []PrevFinding{{Path: "job.go", End: 2, Severity: Major, Category: "bug", Title: "Nil step panics"}},
		Existing:     []vcs.PostedComment{{Path: "job.go", Line: 2, Title: "Nil step panics", Replies: []string{"it is meant to get nil"}, NewReplies: 1}}}
	if res := run(t, fake, in); res.Scores.Quality != 95 || len(res.Repeated) != 0 || len(res.Unresolved()) != 0 {
		t.Errorf("scores %+v repeated %+v", res.Scores, res.Repeated)
	}
	in.Existing[0].Replies, in.Existing[0].NewReplies = nil, 0
	if res := run(t, fake, in); res.Scores.Quality != 60 {
		t.Errorf("without a reply the same commit keeps its scores: %+v", res.Scores)
	}
}
