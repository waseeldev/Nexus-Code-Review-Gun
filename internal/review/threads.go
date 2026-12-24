package review

import (
	"slices"

	"github.com/divmora/code-review-bot/pkg/vcs"
)

// ThreadUpdate is what to say in the thread of an earlier comment, and
// whether to close it or open it again.
type ThreadUpdate struct {
	Thread, Body   string
	Close, Reopen  bool
	Path, Decision string // for the log
}

// ThreadUpdates are the answers this review gives in the threads of earlier
// comments: to people's replies, and to problems that are fixed.
func ThreadUpdates(res *Result, existing []vcs.PostedComment) []ThreadUpdate {
	var out []ThreadUpdate
	add := func(c vcs.PostedComment, state, text string, reopen bool) {
		if c.Thread == "" || slices.ContainsFunc(out, func(u ThreadUpdate) bool { return u.Thread == c.Thread }) {
			return
		}
		out = append(out, ThreadUpdate{Thread: c.Thread, Body: text + "\n\n" + vcs.ThreadTag(c.Fingerprint, state),
			Close: state != vcs.ThreadKept, Reopen: reopen, Path: c.Path, Decision: state})
	}
	for _, rc := range res.ReplyChecks {
		c, reason := rc.comment, vcs.SanitizeModelMarkdown(truncate(rc.Reason, 600))
		switch {
		case !rc.decided, c.NewReplies == 0 && c.Cleared == rc.Accepted:
			// not checked, or answered before with the same result
		case rc.Accepted:
			add(c, vcs.ThreadCleared, "You are right: this finding no longer counts, so I'm closing it.\n\n"+reason, false)
		default:
			add(c, vcs.ThreadKept, "I checked this against the code, and the finding stays.\n\n"+reason, c.Cleared)
		}
	}
	if res.Incomplete || res.TooLarge {
		return out // somebody has to have looked before a problem is called fixed
	}
	open := res.scoreFindings()
	for _, p := range res.fixed {
		// Its file was reviewed again, or is no longer part of the change.
		if !slices.Contains(res.Reviewed, p.Path) && (slices.Contains(res.Unchanged, p.Path) ||
			slices.ContainsFunc(res.Skipped, func(s SkippedFile) bool { return s.Path == p.Path })) {
			continue
		}
		c, ok := commentFor(p.finding(), existing)
		if !ok || c.Resolved || c.Cleared {
			continue
		}
		// The same problem may be reported on another line now.
		if slices.ContainsFunc(open, func(f Finding) bool {
			return f.Path == c.Path && (f.Fingerprint == c.Fingerprint || sameTopic(Finding{Title: f.Title, Kind: f.Kind}, Finding{Title: c.Title}))
		}) {
			continue
		}
		add(c, vcs.ThreadFixed, "This code changed and the new review no longer finds the problem, so I'm closing this. If it is still there, reopen this thread.", false)
	}
	return out
}

// commentFor is the bot's comment for f: by fingerprint, or else by place
// and topic.
func commentFor(f Finding, existing []vcs.PostedComment) (vcs.PostedComment, bool) {
	for _, same := range []func(vcs.PostedComment) bool{
		func(c vcs.PostedComment) bool {
			return c.Path == f.Path && f.Fingerprint != "" && c.Fingerprint == f.Fingerprint
		},
		func(c vcs.PostedComment) bool { return postedBefore(f, []vcs.PostedComment{c}) },
	} {
		if i := slices.IndexFunc(existing, same); i >= 0 {
			return existing[i], true
		}
	}
	return vcs.PostedComment{}, false
}

// HasNewReplies reports whether people answered an open finding since the
// bot last did, with something to check.
func HasNewReplies(prev []PrevFinding, existing []vcs.PostedComment) bool {
	return slices.ContainsFunc(prev, func(p PrevFinding) bool {
		c, _ := commentFor(p.finding(), existing)
		return isProblem(p.finding()) && c.NewReplies > 0 && len(repliesToCheck(c)) > 0
	})
}
