package review

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/divmora/code-review-bot/pkg/diff"
)

// Repository facts for the verifier: a finding may rest on a function that
// doesn't exist, or on a file that nothing uses. A search of the repository
// settles both, so the verifier gets what it found (no extra model call).

const (
	maxFactNames = 6 // per finding
	maxFactGreps = 60
	factsTime    = 20 * time.Second
)

var fileNameRe = regexp.MustCompile(`(?i)\.(jsx?|tsx?|mjs|cjs|vue|s?css|less|py|php|sh|go|java|kt|cs|rb|rs|sql|html?|xml|ya?ml|json|toml|ini|properties|md|txt)$`)

// namedFileRe matches files that others must name to use them. Go, Java, C#
// and Ruby files, migrations and config are used without that.
var namedFileRe = regexp.MustCompile(`(?i)\.(jsx?|tsx?|mjs|cjs|vue|s?css|less|py|php|sh)$`)

// conventionRe matches files a framework or tool finds by their place or
// name (Next.js pages, Frappe doctypes, migrations, entry points).
var conventionRe = regexp.MustCompile(`(?i)(^|/)(pages|app|api|routes|handlers|functions|jobs|tasks|cron|doctype|report|page|web_form|www|patches|migrations?|commands|plugins|public|scripts|bin)/|(^|/)(index|main|app|api|cli|worker|setup|manage|hooks|conftest|__init__|wsgi|asgi|server|install|entrypoint)\.[^/]*$|\.config\.[^/]*$`)

type repoFacts struct {
	in     Input
	change string // every line of the diff
	mu     sync.Mutex
	greps  int
	seen   map[string]bool // word -> found in the repository
}

func newRepoFacts(in Input) *repoFacts {
	if in.Search == nil {
		return nil
	}
	var b strings.Builder
	for i := range in.Files {
		for _, h := range in.Files[i].Hunks {
			for _, l := range h.Lines {
				b.WriteString(l.Text + "\n")
			}
		}
	}
	return &repoFacts{in: in, change: b.String(), seen: map[string]bool{}}
}

// namesIn are the code names and the file paths a finding has in backticks.
func namesIn(f Finding) (names, files []string) {
	for _, m := range backtickRe.FindAllStringSubmatch(f.Title+"\n"+f.Body, -1) {
		for _, tok := range strings.Fields(m[1]) {
			tok = strings.Trim(tok, "()[]{};,:'\"`.!?<>")
			if strings.Contains(tok, "/") || fileNameRe.MatchString(tok) {
				files = append(files, tok)
				continue
			}
			for _, w := range strings.FieldsFunc(tok, func(r rune) bool { return !isWord(r) }) {
				// A word such as "undefined" proves nothing: only names that
				// look like code (camelCase, snake_case).
				codeLike := strings.Contains(strings.Trim(w, "_"), "_") || strings.ToLower(w[1:]) != w[1:] && strings.ToUpper(w) != w
				if codeLike && usefulTerm(w) && (w[0] < '0' || w[0] > '9') {
					names = append(names, w)
				}
			}
		}
	}
	names, files = uniq(names), uniq(files)
	return names[:min(len(names), maxFactNames)], files[:min(len(files), maxFactNames)]
}

func isWord(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

// exists reports whether word is in the change or the repository, outside
// the file at except. When a search can't tell, it says yes.
func (r *repoFacts) exists(ctx context.Context, word, except string) bool {
	if strings.Contains(r.change, word) {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := word + "\x00" + except
	if found, ok := r.seen[key]; ok {
		return found
	}
	if r.greps++; r.greps > maxFactGreps {
		return true
	}
	ms, more, err := r.in.Search.Grep(ctx, word, 20)
	found := err != nil || more || slices.ContainsFunc(ms, func(m Match) bool { return m.Path != except })
	r.seen[key] = found
	return found
}

// unused reports whether p is an unchanged file nothing else names.
func (r *repoFacts) unused(ctx context.Context, p string) bool {
	p = strings.TrimPrefix(path.Clean(p), "/")
	if !namedFileRe.MatchString(p) || conventionRe.MatchString(p) || isTest(p) ||
		slices.ContainsFunc(r.in.Files, func(f diff.File) bool { return f.Path == p || f.OldPath == p }) {
		return false
	}
	if _, err := r.in.Search.File(ctx, p); err != nil {
		return false
	}
	return !r.exists(ctx, fileStem(p), p)
}

const factsNote = `<note>
What a search of the whole repository and this change says about names the candidate findings use.
not_found: the name is nowhere. A finding that rests on such code being there (the change calls, skips or breaks it) is a
false positive. It is fine for a finding to propose adding it, and a name from the language, a framework or a library is
not found either: that alone is nothing against a finding.
unused_file: nothing else names the file. A finding whose harm needs that file to be loaded or run is a false positive,
unless the code shown loads its whole folder or builds its name from parts, or the file looks like one that is started
from outside the code (a script, a page, a job, a request handler): then it proves nothing.
</note>
`

// block renders the facts for findings numbered as in <candidate_findings>.
func (r *repoFacts) block(ctx context.Context, fs []Finding) string {
	if r == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, factsTime)
	defer cancel()
	var b strings.Builder
	for i, f := range fs {
		names, files := namesIn(f)
		var facts strings.Builder
		for _, n := range names {
			if !r.exists(ctx, n, "") {
				facts.WriteString("not_found: " + n + "\n")
			}
		}
		for _, p := range files {
			if r.unused(ctx, p) {
				facts.WriteString("unused_file: " + escapePromptTags(p) + "\n")
			}
		}
		if facts.Len() > 0 {
			fmt.Fprintf(&b, "<for_finding id=\"%d\">\n%s</for_finding>\n", i+1, facts.String())
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n<repo_facts>\n" + factsNote + b.String() + "</repo_facts>\n"
}
