package vcs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestNeutraliseQuickActions(t *testing.T) {
	in := strings.Join([]string{
		"The token check can be bypassed.",
		"/approve",
		"  /merge",
		"see /etc/hosts in the middle of a line",
		"```suggestion:-0+0",
		"/* kept: code in a closed block */",
		"```",
		"```",
		"/close (an unclosed block is not code to GitLab)",
	}, "\n")
	out := NeutraliseQuickActions(in)
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "/") && !strings.HasPrefix(l, "/* kept") {
			t.Errorf("a line still starts with /: %q", l)
		}
	}
	for _, want := range []string{`\/approve`, `  \/merge`, "/* kept: code in a closed block */", `\/close`, "see /etc/hosts"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if NeutraliseQuickActions("no slash here") != "no slash here" {
		t.Error("text without commands is unchanged")
	}
}

func TestNeutraliseMentions(t *testing.T) {
	in := "Ping @all and @alice-b, mail ops@example.com, run `@codereview review`.\n```\n@decorator\n```\n~~~\n@also_code\n~~~\n@bob"
	out := NeutraliseMentions(in)
	for _, want := range []string{"@" + zwsp + "all", "@" + zwsp + "alice-b", "ops@example.com", "`@codereview review`", "\n@decorator\n", "\n@also_code\n", "@" + zwsp + "bob"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestNeutraliseMentionsEdgeCases(t *testing.T) {
	// Unpaired backticks, escaped backticks, and unclosed fences must not
	// disable mention neutralisation.
	cases := []struct {
		in, want string
	}{
		{"unclosed ` @all", "unclosed ` @" + zwsp + "all"},
		{"escaped \\`@all\\`", "escaped \\`@" + zwsp + "all\\`"},
		{"```\nunclosed fence\n@team", "```\nunclosed fence\n@" + zwsp + "team"},
		{"\\@all", "\\@" + zwsp + "all"},
		{"```x```\n@team\n```", "```x```\n@" + zwsp + "team\n```"},
		{"double ``@safe`` then @unsafe", "double ``@safe`` then @" + zwsp + "unsafe"},
	}
	for _, c := range cases {
		if got := NeutraliseMentions(c.in); got != c.want {
			t.Errorf("NeutraliseMentions(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSanitizeModelMarkdownAndMarkers(t *testing.T) {
	in := "Hello\n<!-- codereview:reviewed_sha=deadbeef -->\n[//]: # (codereview:state=abc)\n![track](https://evil.example/px.png)\n<img src=x onerror=alert(1)>\n<details><summary>fake</summary></details>\n`<!-- codereview:fp=123 -->` and `<img src=y>` and `List<String>`"
	out := SanitizeModelMarkdown(in)
	if strings.Contains(out, "<!-- codereview:") {
		t.Errorf("raw HTML marker survived: %q", out)
	}
	if strings.Contains(out, "[//]: # (codereview:") {
		t.Errorf("bitbucket marker survived: %q", out)
	}
	if strings.Contains(out, "![track]") {
		t.Errorf("markdown image survived: %q", out)
	}
	if strings.Contains(out, "<img src=x") || strings.Contains(out, "<details>") {
		t.Errorf("dangerous HTML survived outside code: %q", out)
	}
	if !strings.Contains(out, "`<img src=y>`") || !strings.Contains(out, "`List<String>`") {
		t.Errorf("inline code examples should be preserved: %q", out)
	}
}

// Issue #19: a model-written finding body with /approve must not reach
// GitLab as a line starting with /.
func TestGitLabPostsNoQuickActions(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		for _, k := range []string{"body", "description"} {
			if v, ok := m[k].(string); ok {
				bodies = append(bodies, v)
			}
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := NewGitLab(srv.URL, "t", false)
	pr := &PR{Ref: Ref{Platform: GitLab, Repo: "g/p", Number: 7}, HeadSHA: "h"}
	evil := "Looks fine.\n/approve\n/merge\ncc @all"
	ctx := context.Background()
	if _, err := c.PostInline(ctx, pr, "", []Comment{{Path: "a.go", Line: 3, Body: evil}}); err != nil {
		t.Fatal(err)
	}
	_ = c.PostComment(ctx, pr, evil)
	_ = c.UpsertSummary(ctx, pr, &BotState{SummaryID: "9"}, evil)
	desc := "Author text\n/label ~x\n" + evil
	_ = c.UpdatePR(ctx, pr, nil, &desc)
	if len(bodies) != 4 {
		t.Fatalf("bodies = %d", len(bodies))
	}
	for _, b := range bodies {
		for _, l := range strings.Split(b, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "/") {
				t.Errorf("posted a line starting with /: %q in %q", l, b)
			}
		}
	}
	if strings.Contains(bodies[0], "@all") || !strings.Contains(bodies[3], "Author text") {
		t.Errorf("mentions in comments, author text in the description: %q / %q", bodies[0], bodies[3])
	}
}

// Each case hides an image, a tag and a mention in text that a simpler
// reading of Markdown takes for code (or misses).
func TestFiltersCannotBeBypassed(t *testing.T) {
	const x = "![x](https://evil.example/p.png) <img src=x> @alice"
	for name, in := range map[string]string{
		"nested brackets":           "![a [b]](https://evil.example/p.png) @alice",
		"alt over two lines":        "![a\nb](https://evil.example/p.png) @alice",
		"reference image":           "![r] @alice\n\n[r]: https://evil.example/p.png",
		"two bangs":                 "!![x](https://evil.example/p.png) @alice",
		"after a two-line span":     "`a\nb` " + x + " `c`",
		"span across list items":    "- `\n- " + x + " `",
		"pairing shifted by a list": "`\n- `\n  b` " + x + " `c`",
		"four-space fence":          "text\n    ```\n" + x + "\n    ```",
		"fence left by a list":      "- a\n  ```\n" + x + "\n  ```",
		"fence closed at margin":    "  ```\na\n```\n" + x + "\n```",
		"longer fence":              "````\na\n```\n````\n" + x + "\n```\n",
		"indented false closer":     "```\na\n    ```\n```\n" + x + "\n```",
		"code in an HTML block":     "<div>\n`<img src=x>` @alice",
		"table cells":               "a | b\n--|--\n` | " + x + " `",
		"list fence then margin":    "- ```\n  a\n  ```\n" + x + "\n  ```",
		"fence as table header":     "```|" + x + "\n--|--\n\n```",
		"mention after a dot":       "Done.@alice",
	} {
		out := NeutraliseMentions(SanitizeModelMarkdown(in))
		if strings.Contains(out, "![") || strings.Contains(out, "@alice") {
			t.Errorf("%s: survived in %q", name, out)
		}
		if strings.Contains(out, "<img") && name != "code in an HTML block" {
			t.Errorf("%s: tag survived in %q", name, out)
		}
	}
	// Once the tag before it is escaped, the code really is code.
	for _, in := range []string{"<div>\n`<img src=x>`", "<b title=\"`\">" + x + " `"} {
		if out := SanitizeModelMarkdown(in); out != "&lt;"+in[1:] {
			t.Errorf("only the tag is escaped: %q", out)
		}
	}
	// Code stays byte for byte: a suggestion is committed as it is.
	for _, in := range []string{
		"```suggestion\n@frappe.whitelist()\ndef f(x: List[str]): return \"<img>\" # ![x](y)\n```",
		"1. Do:\n   ```py\n   x = 1\n   ```\n\n```suggestion\n@frappe.whitelist()\n```",
		"Use `@frappe.whitelist()` and `a || b`, not `List<String>`.",
		"| a |\n|---|\n| `@x` |",
	} {
		if out := NeutraliseMentions(SanitizeModelMarkdown(in)); out != in {
			t.Errorf("code changed:\n%q\n%q", in, out)
		}
	}
}
