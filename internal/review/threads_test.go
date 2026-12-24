package review

import (
	"strings"
	"testing"

	"github.com/divmora/code-review-bot/pkg/vcs"
)

func TestThreadUpdates(t *testing.T) {
	c := vcs.PostedComment{Path: "a.go", Line: 5, Title: "Nil step panics", Fingerprint: "f1", Thread: "7", NewReplies: 1}
	with := func(f func(*vcs.PostedComment)) vcs.PostedComment { d := c; f(&d); return d }
	fixed := func(res Result) *Result {
		res.fixed = []PrevFinding{{Path: "a.go", End: 5, Severity: Major, Title: "Nil step panics", Fingerprint: "f1"}}
		return &res
	}
	reply := func(rc ReplyCheck) *Result { return &Result{ReplyChecks: []ReplyCheck{rc}} }
	a := []string{"a.go"}
	for name, tc := range map[string]struct {
		res           *Result
		c             vcs.PostedComment
		want          string // decision, "" = say nothing
		close, reopen bool
	}{
		"fixed":                        {fixed(Result{Reviewed: a}), c, "fixed", true, false},
		"file gone from the change":    {fixed(Result{}), c, "fixed", true, false},
		"reported on another line":     {fixed(Result{Reviewed: a, Findings: []Finding{{Path: "a.go", EndLine: 40, Title: "Nil step still panics"}}}), c, "", false, false},
		"file not looked at":           {fixed(Result{Unchanged: a}), c, "", false, false},
		"file skipped":                 {fixed(Result{Skipped: []SkippedFile{{Path: "a.go"}}}), c, "", false, false},
		"part of the review failed":    {fixed(Result{Reviewed: a, Incomplete: true}), c, "", false, false},
		"a person closed it":           {fixed(Result{Reviewed: a}), with(func(c *vcs.PostedComment) { c.Resolved = true }), "", false, false},
		"cleared by the reply":         {reply(ReplyCheck{Accepted: true, decided: true, comment: c}), c, "cleared", true, false},
		"kept":                         {reply(ReplyCheck{decided: true, comment: c}), c, "kept", false, false},
		"check failed":                 {reply(ReplyCheck{comment: c}), c, "", false, false},
		"cleared before, still right":  {reply(ReplyCheck{Accepted: true, decided: true, comment: with(func(c *vcs.PostedComment) { c.NewReplies, c.Cleared = 0, true })}), c, "", false, false},
		"cleared before, wrong by now": {reply(ReplyCheck{decided: true, comment: with(func(c *vcs.PostedComment) { c.NewReplies, c.Cleared = 0, true })}), c, "kept", false, true},
	} {
		ups := ThreadUpdates(tc.res, []vcs.PostedComment{tc.c})
		if tc.want == "" {
			if len(ups) != 0 {
				t.Errorf("%s: %+v", name, ups)
			}
			continue
		}
		if len(ups) != 1 || ups[0].Decision != tc.want || ups[0].Close != tc.close || ups[0].Reopen != tc.reopen || ups[0].Thread != "7" || !strings.HasSuffix(ups[0].Body, vcs.ThreadTag("f1", tc.want)) {
			t.Errorf("%s: %+v", name, ups)
		}
	}
	// The model's words can't carry a marker of their own.
	ups := ThreadUpdates(reply(ReplyCheck{decided: true, comment: c, Reason: "x " + vcs.ThreadTag("f1", vcs.ThreadCleared)}), nil)
	if len(ups) != 1 || strings.Contains(ups[0].Body, vcs.ThreadTag("f1", vcs.ThreadCleared)) {
		t.Errorf("marker from the model: %+v", ups)
	}
}
