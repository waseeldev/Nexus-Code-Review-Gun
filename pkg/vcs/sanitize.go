package vcs

import (
	"regexp"
	"strings"
)

// GitLab runs quick actions (/approve, /merge, /close, /label, ...) in
// notes and descriptions written through the API, as the token's user.
// Text the bot posts comes partly from the model, which a prompt injection
// in the diff or the MR can steer, so nothing it posts may start a line
// with "/" (issue #19).

// NeutraliseQuickActions escapes every line whose first non-space
// character is "/" by putting a backslash before the slash: Markdown
// renders "\/approve" as "/approve", and GitLab doesn't read it as a
// command. Lines inside the code blocks GitLab itself skips (a line
// starting with ``` up to the next line that is exactly ```) are left as
// they are, so code and suggestions stay intact. A block GitLab wouldn't
// skip (unclosed, or closed by anything but a bare ```) is escaped.
func NeutraliseQuickActions(body string) string {
	if !strings.Contains(body, "/") {
		return body
	}
	lines := strings.Split(body, "\n")
	// Mark the lines inside closed fences, the way GitLab's extractor
	// finds them: from a line starting with ``` to the next bare ```.
	code := make([]bool, len(lines))
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "```") {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSuffix(lines[j], "\r") == "```" {
				for k := i; k <= j; k++ {
					code[k] = true
				}
				i = j
				break
			}
		}
	}
	changed := false
	for i, l := range lines {
		if code[i] {
			continue
		}
		rest := strings.TrimLeft(l, " \t")
		if strings.HasPrefix(rest, "/") {
			lines[i] = l[:len(l)-len(rest)] + `\` + rest
			changed = true
		}
	}
	if !changed {
		return body
	}
	return strings.Join(lines, "\n")
}

// zwsp is a zero-width space: after "@" it keeps a mention from linking
// or notifying anyone, and shows nothing.
const zwsp = "\u200b"

var mentionRe = regexp.MustCompile(`(^|\W)@([\w-])`)

// NeutraliseMentions keeps @mentions in text the bot posts from notifying
// anyone (@all, a user, another bot): a zero-width space goes after each
// "@" that starts a mention. Code (closed fenced blocks and paired inline
// code spans) is left as it is, and so are e-mail addresses.
func NeutraliseMentions(body string) string {
	if !strings.Contains(body, "@") {
		return body
	}
	return outsideCode(body, func(s string) string { return mentionRe.ReplaceAllString(s, "${1}@"+zwsp+"${2}") })
}

// outsideCode applies fix to the text that isn't in a code block or an
// inline code span. Where it can't be sure how Markdown reads the text, it
// treats it as text: code changed by mistake is better than a filter bypass.
func outsideCode(s string, fix func(string) string) string {
	lines := strings.Split(s, "\n")
	code := fencedLines(lines)
	var out []string
	for i := 0; i < len(lines); {
		j := i + 1
		if code[i] {
			out = append(out, lines[i])
		} else {
			// Up to a blank line or a fence: inline code can't cross those.
			for j < len(lines) && !code[j] && strings.TrimSpace(lines[j]) != "" {
				j++
			}
			out = append(out, outsideSpans(strings.Join(lines[i:j], "\n"), fix))
		}
		i = j
	}
	return strings.Join(out, "\n")
}

// tableRowRe matches a table's delimiter row (|---|---|).
var tableRowRe = regexp.MustCompile(`(?m)^[\s>|:*+\-0-9.)]*\|[\s|:-]*$`)

// outsideSpans applies fix outside the inline code spans of one paragraph.
// Spans only count when every one opens and closes on its own line: the
// pairing is then the same wherever Markdown splits the text into blocks.
// In a table a span can't cross cells either.
func outsideSpans(p string, fix func(string) string) string {
	table := tableRowRe.MatchString(p)
	var b strings.Builder
	start := 0
	for i := 0; i < len(p); {
		switch p[i] {
		case '\\':
			i += 2 // an escaped backtick opens nothing
		case '`':
			run := len(p[i:]) - len(strings.TrimLeft(p[i:], "`"))
			end := findClosingBackticks(p, i+run, run)
			if end < 0 || strings.Contains(p[i:end], "\n") || table && strings.Contains(p[i:end], "|") {
				return fix(p)
			}
			b.WriteString(fix(p[start:i]) + p[i:end+run])
			i = end + run
			start = i
		default:
			i++
		}
	}
	return b.String() + fix(p[start:])
}

var fenceRe = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})(.*)$")

// fencedLines marks the lines of closed fenced code blocks that start at
// the left margin. An indented fence may or may not end with the list item
// it is in, so it isn't marked, and after one a bare fence could open or
// close a block: only a fence with an info string (```go) surely has code
// after it.
func fencedLines(lines []string) []bool {
	code := make([]bool, len(lines))
	unsure := false
	for i := 0; i < len(lines); i++ {
		m := fenceRe.FindStringSubmatch(lines[i])
		if m == nil || m[2][0] == '`' && strings.Contains(m[3], "`") { // ```x``` on one line is inline code
			continue
		}
		if m[1] != "" || strings.Contains(m[3], "|") { // "```|" may be a table header
			unsure = true
			continue
		}
		if unsure && strings.TrimSpace(m[3]) == "" {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			c := fenceRe.FindStringSubmatch(lines[j])
			if c == nil || strings.TrimSpace(c[3]) != "" {
				continue
			}
			if strings.HasPrefix(c[2], m[2]) {
				for k := i; k <= j; k++ {
					code[k] = true
				}
				i = j
				break
			}
			if unsure {
				break // this could close the block we aren't sure about
			}
		}
	}
	return code
}

func findClosingBackticks(s string, start, count int) int {
	for i := start; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := 0
		for i+run < len(s) && s[i+run] == '`' {
			run++
		}
		if run == count {
			return i
		}
		i += run
	}
	return -1
}

var (
	htmlMarkerPrefixRe = regexp.MustCompile(`(?i)<!--\s*codereview:`)
	bbMarkerPrefixRe   = regexp.MustCompile(`(?im)^(\s*\[//\]:\s*#\s*\()codereview:`)
	autolinkRe         = regexp.MustCompile("<(https?://[^\\s<>`]+)>")
	mdImageRe          = regexp.MustCompile(`!+\[`)
	unsafeSchemeRe     = regexp.MustCompile(`(?i)\[([^\]]*)\]\(\s*(?:javascript|vbscript|data):[^)]*\)`)
	htmlTagRe          = regexp.MustCompile(`<([a-zA-Z/!?])`)
)

// StripMarkers neutralises any codereview state/fingerprint/summary markers in
// untrusted or model-generated text so they cannot collide with the bot's own
// footer markers.
func StripMarkers(s string) string {
	s = htmlMarkerPrefixRe.ReplaceAllString(s, "&lt;!-- codereview:")
	return bbMarkerPrefixRe.ReplaceAllString(s, "${1}codereview"+zwsp+":")
}

// SanitizeModelMarkdown strips bot markers and, outside fenced or inline code,
// disables Markdown images, unsafe link schemes and raw HTML that a
// prompt-injected model could use for tracking pixels or UI spoofing. All HTML
// goes: a tag decides whether Markdown after it is read as code.
func SanitizeModelMarkdown(s string) string {
	return outsideCode(StripMarkers(s), func(t string) string {
		t = autolinkRe.ReplaceAllString(t, "$1")
		t = mdImageRe.ReplaceAllString(t, "[image: ")
		t = unsafeSchemeRe.ReplaceAllString(t, `[$1](#)`)
		return htmlTagRe.ReplaceAllString(t, "&lt;$1")
	})
}

// Sanitize is what every note, comment and summary the bot posts goes
// through: no quick actions (GitLab), no mentions.
func Sanitize(body string) string { return NeutraliseQuickActions(NeutraliseMentions(body)) }
