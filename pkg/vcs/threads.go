package vcs

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
)

// What the bot last said in the thread of one of its comments, kept in a
// marker in that answer.
const (
	ThreadFixed   = "fixed"   // the problem is gone; the bot closed the thread
	ThreadCleared = "cleared" // a reply showed the finding was wrong; closed
	ThreadKept    = "kept"    // the replies so far don't change the finding
)

var threadRe = regexp.MustCompile(`<!-- codereview:thread=([a-f0-9]+:(fixed|cleared|kept)) -->`)

// ThreadTag marks the bot's answer in the thread of the comment with this
// fingerprint.
func ThreadTag(fingerprint, state string) string {
	return "<!-- codereview:thread=" + fingerprint + ":" + state + " -->"
}

// ThreadClient is a Client that can answer in, resolve and reopen the
// threads of the bot's comments (not the local client). thread is a
// PostedComment's Thread.
type ThreadClient interface {
	ReplyToThread(ctx context.Context, pr *PR, thread, body string) error
	ResolveThread(ctx context.Context, pr *PR, thread string, resolved bool) error
}

// addReply records a later comment in the thread, by the bot or by others.
func (pc *PostedComment) addReply(body string, bot bool) {
	if !bot {
		pc.Replies = append(pc.Replies, body)
		pc.NewReplies++
		return
	}
	if m := lastSubmatch(threadRe, body); m != nil && m[1] == pc.Fingerprint+":"+m[2] {
		pc.NewReplies, pc.Cleared, pc.fixed = 0, m[2] == ThreadCleared, m[2] == ThreadFixed
	}
}

// settleThreads applies what the bot itself did to its threads: a problem
// it closed as fixed is forgotten, so that it is posted again if it comes
// back, and closing a cleared one isn't a person dismissing it.
func (st *BotState) settleThreads() {
	kept := st.Comments[:0:0]
	for _, c := range st.Comments {
		if c.fixed {
			delete(st.Fingerprints, c.Fingerprint)
		}
	}
	for _, c := range st.Comments {
		if c.fixed {
			continue
		}
		if c.Fingerprint != "" {
			st.Fingerprints[c.Fingerprint] = true
		}
		c.Resolved = c.Resolved && !c.Cleared
		kept = append(kept, c)
	}
	st.Comments = kept
}

func (g *GitLabClient) threadPath(pr *PR, thread string) string {
	return g.mrPath(pr.Ref) + "/discussions/" + url.PathEscape(thread)
}

// ReplyToThread adds a note to the discussion.
func (g *GitLabClient) ReplyToThread(ctx context.Context, pr *PR, thread, body string) error {
	_, err := g.r.do(ctx, "POST", g.threadPath(pr, thread)+"/notes", map[string]string{"body": g.sign(pr.Ref, Sanitize(body))}, nil)
	return err
}

// ResolveThread needs the Developer role (or the merge request's author).
func (g *GitLabClient) ResolveThread(ctx context.Context, pr *PR, thread string, resolved bool) error {
	_, err := g.r.do(ctx, "PUT", g.threadPath(pr, thread), map[string]bool{"resolved": resolved}, nil)
	return err
}

// ReplyToThread answers the review comment that starts the thread.
func (g *GitHubClient) ReplyToThread(ctx context.Context, pr *PR, thread, body string) error {
	_, err := g.r.do(ctx, "POST", fmt.Sprintf("/repos/%s/pulls/%d/comments/%s/replies", repoPath(pr.Repo), pr.Number, url.PathEscape(thread)),
		map[string]string{"body": g.sign(pr.Ref, Sanitize(body))}, nil)
	return err
}

// ResolveThread uses GraphQL: REST can't resolve.
func (g *GitHubClient) ResolveThread(ctx context.Context, pr *PR, thread string, resolved bool) error {
	id, err := strconv.ParseInt(thread, 10, 64)
	if err != nil {
		return fmt.Errorf("github: bad thread %q", thread)
	}
	threads, err := g.reviewThreads(ctx, pr)
	if err != nil {
		return err
	}
	t, ok := threads[id]
	if !ok {
		return fmt.Errorf("github: no review thread for comment %d", id)
	}
	if t.resolved == resolved {
		return nil
	}
	name := "resolveReviewThread"
	if !resolved {
		name = "unresolveReviewThread"
	}
	var v struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	q := "mutation($id: ID!) { " + name + "(input: {threadId: $id}) { thread { id } } }"
	if _, err := g.r.do(ctx, "POST", g.graphqlURL(), map[string]any{"query": q, "variables": map[string]any{"id": t.id}}, &v); err != nil {
		return err
	}
	if len(v.Errors) > 0 {
		return fmt.Errorf("github graphql: %s", v.Errors[0].Message)
	}
	return nil
}

// ReplyToThread answers the comment that starts the thread.
func (b *BitbucketClient) ReplyToThread(ctx context.Context, pr *PR, thread, body string) error {
	id, err := strconv.ParseInt(thread, 10, 64)
	if err != nil {
		return fmt.Errorf("bitbucket: bad thread %q", thread)
	}
	_, err = b.r.do(ctx, "POST", b.prPath(pr.Ref)+"/comments", map[string]any{"content": b.bbContent(pr.Ref, body), "parent": map[string]int64{"id": id}}, nil)
	return err
}

// ResolveThread resolves or reopens the comment's thread.
func (b *BitbucketClient) ResolveThread(ctx context.Context, pr *PR, thread string, resolved bool) error {
	method := "POST"
	if !resolved {
		method = "DELETE"
	}
	_, err := b.r.do(ctx, method, b.prPath(pr.Ref)+"/comments/"+url.PathEscape(thread)+"/resolve", nil, nil)
	return err
}

var (
	_ ThreadClient = (*GitHubClient)(nil)
	_ ThreadClient = (*GitLabClient)(nil)
	_ ThreadClient = (*BitbucketClient)(nil)
)
