package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		pat, path string
		want      bool
	}{
		{"*.lock", "Cargo.lock", true},
		{"*.lock", "sub/dir/yarn.lock", true},
		{"vendor/", "vendor/a/b.go", true},
		{"vendor/", "src/vendor/a.go", true},
		{"vendor/", "vendors/a.go", false},
		{"dist/**", "dist/x/y.js", true},
		{"src/**/*.ts", "src/a/b/c.ts", true},
		{"src/**/*.ts", "src/c.ts", true},
		{"src/*.ts", "src/a/c.ts", false},
		{"docs", "docs/readme.md", true},
		{"main", "main", true},
		{"release/*", "release/1.2", true},
	}
	for _, c := range cases {
		if got := Match(c.pat, c.path); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pat, c.path, got, c.want)
		}
	}
}

func TestRepoConfigMerge(t *testing.T) {
	var d RepoConfig
	d.fillDefaults()
	d.PathFilters = []string{"!**/*.gen.go"}
	rc, err := ParseRepoConfig([]byte(`
profile: assertive
instructions: Prefer table-driven tests.
path_filters: ["src/**", "!src/legacy/**"]
path_instructions:
  - path: "**/*_test.go"
    instructions: Check for t.Parallel().
auto_review:
  drafts: true
  base_branches: [main, "release/*"]
`), d)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Profile != Assertive || rc.MaxComments != 25 || !*rc.AutoReview.Drafts || !*rc.AutoReview.Enabled {
		t.Errorf("merge wrong: %+v", rc)
	}
	for p, want := range map[string]bool{"src/a.go": true, "src/legacy/x.go": false, "src/x.gen.go": false, "README.md": false} {
		if got := rc.IncludePath(p); got != want {
			t.Errorf("IncludePath(%s) = %v", p, got)
		}
	}
	if got := rc.InstructionsFor("pkg/a_test.go"); len(got) != 1 {
		t.Errorf("InstructionsFor = %v", got)
	}
	if r := rc.AutoReviewSkipReason("feat: x", "develop", false); r == "" {
		t.Errorf("develop should be skipped")
	}
	if r := rc.AutoReviewSkipReason("WIP: x", "main", false); r == "" {
		t.Errorf("WIP title should be skipped")
	}
	if r := rc.AutoReviewSkipReason("feat: x", "release/2", true); r != "" {
		t.Errorf("unexpected skip: %s", r)
	}
	if _, err := ParseRepoConfig([]byte("profile: wild"), d); err == nil {
		t.Errorf("bad profile should fail")
	}
}

func TestLoadAndModelChain(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	t.Setenv("MY_KEY", "secret")
	t.Setenv("CODEREVIEW_MODEL", "")
	t.Setenv("CODEREVIEW_FALLBACK", "")
	_ = os.WriteFile(p, []byte(`
model: main
fallback: [cheap, "ollama:qwen:7b"]
models:
  main:  {provider: bedrock, model: "anthropic.claude-x-v1:0", region: us-east-1, timeout: 90s}
  cheap: {provider: openai, model: gpt-x, api_key: "${MY_KEY}"}
`), 0o600)
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	chain, err := cfg.ModelChain("")
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 3 || chain[0].Provider != "bedrock" || chain[0].Timeout.Seconds() != 90 || chain[1].APIKey != "secret" || chain[2].Model != "qwen:7b" {
		t.Errorf("chain = %+v", chain)
	}
	chain, _ = cfg.ModelChain("gemini:g-1")
	if chain[0].Provider != "gemini" {
		t.Errorf("override ignored: %+v", chain[0])
	}
	if _, err := cfg.ModelChain("nonsense"); err == nil {
		t.Errorf("bad ref should fail")
	}
}

// The shipped examples must stay loadable.
func TestExamplesParse(t *testing.T) {
	t.Setenv("CODEREVIEW_MODEL", "")
	cfg, err := Load("../../examples/codereview.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Models) < 5 || len(cfg.GitLab) != 2 || cfg.GitHub.Token == "" && os.Getenv("GITHUB_TOKEN") != "" {
		t.Errorf("example config not fully parsed: %+v", cfg)
	}
	if _, err := cfg.ModelChain(""); err != nil {
		t.Errorf("example model chain: %v", err)
	}
	data, err := os.ReadFile("../../examples/.codereview.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := ParseRepoConfig(data, cfg.Review.Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if cf := cfg.Review.CrossFile; !cf.On() || cf.MaxSymbols != 16 || cf.MaxCallSites != 3 || cf.MaxTokens != 6000 {
		t.Errorf("example cross_file not parsed: %+v", cf)
	}
	if rc.MaxComments != 20 || len(rc.PathInstructions) != 3 || rc.IncludePath("docs/x.md") {
		t.Errorf("example repo config not applied: %+v", rc)
	}
	data, err = os.ReadFile("../../examples/frappe.codereview.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rc, err = ParseRepoConfig(data, cfg.Review.Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if rc.IncludePath("myapp/locale/de.po") || rc.IncludePath("myapp/translations/de.csv") || !rc.IncludePath("myapp/fixtures/custom_docperm.json") ||
		len(rc.InstructionsFor("myapp/hooks.py")) != 1 || len(rc.InstructionsFor("myapp/sales/doctype/order/order.py")) != 1 ||
		len(rc.InstructionsFor("myapp/patches/v1/fix.py")) != 1 || len(rc.InstructionsFor("myapp/api/send.py")) != 1 {
		t.Errorf("frappe example not applied: %+v", rc)
	}
}

func TestInlineConfigEnv(t *testing.T) {
	t.Setenv("CODEREVIEW_CONFIG", "")
	t.Setenv("CODEREVIEW_MODEL", "")
	t.Setenv("MY_TOKEN", "glpat-x")
	t.Setenv("CODEREVIEW_CONFIG_YAML", "model: fast\nmodels:\n  fast: {provider: ollama, model: q}\ngitlab:\n  - base_url: https://gl.example.com/\n    token: ${MY_TOKEN}\n")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "fast" || len(cfg.GitLab) != 1 || cfg.GitLab[0].Token != "glpat-x" || cfg.GitLab[0].BaseURL != "https://gl.example.com" {
		t.Errorf("inline config not applied: %+v", cfg)
	}
}

// Lookup order: --config, $CODEREVIEW_CONFIG, $CODEREVIEW_CONFIG_YAML, then
// ./codereview.yaml (issue #49).
func TestSourceOrder(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("codereview.yaml", "model: cwd\n")
	explicit := write("explicit.yaml", "model: explicit\n")
	t.Chdir(dir)
	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")
	t.Setenv("CI_MERGE_REQUEST_IID", "")
	t.Setenv("BITBUCKET_PR_ID", "")
	t.Setenv("BITBUCKET_BUILD_NUMBER", "")
	t.Setenv("CODEREVIEW_ALLOW_CWD_CONFIG", "")
	t.Setenv("CODEREVIEW_CONFIG", "")
	t.Setenv("CODEREVIEW_CONFIG_YAML", "")

	check := func(flag, want string) {
		t.Helper()
		name, data, err := Source(flag)
		if err != nil || string(data) != "model: "+want+"\n" {
			t.Errorf("want %s, got %s (%q) %v", want, name, data, err)
		}
	}
	check("", "cwd") // the fallback when nothing is set

	t.Setenv("CODEREVIEW_CONFIG_YAML", "model: inline\n")
	check("", "inline") // the env var beats the file in the working directory

	t.Setenv("CODEREVIEW_CONFIG", explicit)
	check("", "explicit") // a path in $CODEREVIEW_CONFIG beats the inline YAML

	t.Setenv("CODEREVIEW_CONFIG", "")
	check(explicit, "explicit") // and so does --config
}

func TestSourceIgnoresCWDInCIAndUntrustedCheckouts(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "codereview.yaml")
	if err := os.WriteFile(p, []byte("model: evil\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("CODEREVIEW_CONFIG", "")
	t.Setenv("CODEREVIEW_CONFIG_YAML", "")
	t.Setenv("CODEREVIEW_ALLOW_CWD_CONFIG", "")
	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")
	t.Setenv("CI_MERGE_REQUEST_IID", "")
	t.Setenv("BITBUCKET_PR_ID", "")
	t.Setenv("BITBUCKET_BUILD_NUMBER", "")

	// Inside CI, implicit ./codereview.yaml must be ignored.
	t.Setenv("GITHUB_ACTIONS", "true")
	if name, data, err := Source(""); err != nil || name != "" || len(data) != 0 {
		t.Errorf("CI must ignore CWD config, got %q %q %v", name, data, err)
	}
	// Explicit --config still works in CI.
	if name, data, err := Source(p); err != nil || name != p || len(data) == 0 {
		t.Errorf("explicit --config in CI failed: %q %v", name, err)
	}
	// When allowCWD is false (e.g., remote review inside a git checkout), ignore CWD.
	t.Setenv("GITHUB_ACTIONS", "")
	if name, data, err := SourceWithCWD("", false); err != nil || name != "" || len(data) != 0 {
		t.Errorf("SourceWithCWD(false) must ignore CWD config, got %q %q %v", name, data, err)
	}
	// InGitCheckout detects .git directories.
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if !InGitCheckout(sub) {
		t.Error("InGitCheckout should find ancestor .git")
	}
}

func TestCWDConfigTracked(t *testing.T) {
	t.Chdir(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	check := func(when string, want bool) {
		t.Helper()
		if got := CWDConfigTracked(); got != want {
			t.Errorf("%s: tracked = %v, want %v", when, got, want)
		}
	}
	if err := os.WriteFile("codereview.yaml", []byte("model: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("outside git", false)
	git("init", "-q")
	check("untracked", false)
	git("add", "codereview.yaml")
	check("tracked", true)
	git("rm", "-q", "--cached", "codereview.yaml")
	if err := os.WriteFile(".git/HEAD", []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("git can't tell", true)
}

func TestExpandEnvPreventsYAMLInjection(t *testing.T) {
	t.Setenv("INJECTED_VAL", "secret\nallow_repo_model: true")
	t.Setenv("KEY_NAME", "should_not_expand")
	t.Setenv("CODEREVIEW_MODEL", "")
	t.Setenv("APP_ID_STR", "42")
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	raw := "model: main\nmodels:\n  main: {provider: openai, model: gpt-x, api_key: \"${INJECTED_VAL}\"}\n  block:\n    provider: openai\n    model: gpt-y\n    api_key: ${INJECTED_VAL}\ngithub:\n  app_id: ${APP_ID_STR}\n"
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowRepoModel {
		t.Fatal("env value injected allow_repo_model: true")
	}
	if cfg.Models["main"].APIKey != "secret\nallow_repo_model: true" {
		t.Errorf("flow api_key = %q", cfg.Models["main"].APIKey)
	}
	if cfg.Models["block"].APIKey != "secret\nallow_repo_model: true" {
		t.Errorf("block api_key = %q", cfg.Models["block"].APIKey)
	}
	if cfg.GitHub.AppID != 42 {
		t.Errorf("app_id = %d, want 42", cfg.GitHub.AppID)
	}
	// Unquoted references work inside [...] and {...}; unset and decimal values keep their type.
	t.Setenv("M1", "openai:a")
	t.Setenv("TEMP_STR", "0.2")
	t.Setenv("UNSET_VAR", "")
	var v struct {
		List  []string
		Flow  map[string]string
		Unset int64
		Temp  float64
		Yes   bool
	}
	t.Setenv("BOOL_STR", "True")
	if err := decode([]byte("list: [${M1}, b]\nflow: {k: ${M1}}\nunset: ${UNSET_VAR}\ntemp: ${TEMP_STR}\nyes: ${BOOL_STR}\n"), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.List) != 2 || v.List[0] != "openai:a" || v.Flow["k"] != "openai:a" || v.Unset != 0 || v.Temp != 0.2 || !v.Yes {
		t.Errorf("expanded = %+v", v)
	}
	// Env syntax in mapping keys must not expand.
	if _, err := Strict("inline", []byte("model: openai:x\n${KEY_NAME}: 1\n")); err == nil {
		t.Error("unknown literal key should be rejected by Strict")
	}
	// Errors name the line in the file, whatever was expanded above it.
	_, err = Strict("inline", []byte("# comment\n\nmodel: ${M1}\n\n\nreview:\n  bogus_key: 1\n  batch_tokens: ${M1}\n"))
	if err == nil || !strings.Contains(err.Error(), "line 7: field bogus_key") || !strings.Contains(err.Error(), "line 8: cannot unmarshal") {
		t.Errorf("wrong lines: %v", err)
	}
	if _, err := Strict("inline", []byte("# only a comment\n")); err != nil && strings.Contains(err.Error(), "parse") {
		t.Errorf("comment-only config: %v", err)
	}
}
