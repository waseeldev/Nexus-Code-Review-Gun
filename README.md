# Nexus Code Review Gun

[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](https://opensource.org/licenses/Apache-2.0)
[![CI/CD](https://github.com/waseeldev/Nexus-Code-Review-Gun/actions/workflows/ci.yml/badge.svg)](https://github.com/waseeldev/Nexus-Code-Review-Gun/actions)
[![Go Version](https://img.shields.io/github/go-mod/go-version/waseeldev/Nexus-Code-Review-Gun)](go.mod)
[![CodeQL](https://github.com/waseeldev/Nexus-Code-Review-Gun/actions/workflows/codeql.yml/badge.svg)](https://github.com/waseeldev/Nexus-Code-Review-Gun/actions/workflows/codeql.yml)
[![Latest release](https://img.shields.io/github/v/release/waseeldev/Nexus-Code-Review-Gun)](https://github.com/waseeldev/Nexus-Code-Review-Gun/releases/latest)
[![Security Policy](https://img.shields.io/badge/Security-Policy-green.svg)](SECURITY.md)

AI code review for **GitHub**, **GitLab** and **Bitbucket Cloud** that works with **any LLM provider**: OpenAI, Anthropic, Google Gemini, AWS Bedrock, Azure OpenAI, Ollama, OpenRouter, Groq, DeepSeek, Mistral, xAI, Together, LiteLLM or any OpenAI-compatible server. Switching provider is a one-line config change.

Each run reviews **one** pull/merge request, or your local changes:

- **CI/CD**: a GitHub Action, GitLab CI job or Bitbucket Pipelines step reviews every push to a PR. There's no server to host.
- **CLI**: review a PR/MR by URL, or your uncommitted changes before you push.

**Contents**

- Start: [Quick start](#quick-start-cli) · [Providers](#switching-providers) · [Run in CI](#run-in-ci) · [Block merging](#block-merging-on-the-result) · [Troubleshooting](#troubleshooting)
- What it does: [What a review contains](#what-a-review-contains) · [Guardrails](#guardrails) · [How it works](#how-it-works) · [Scores](#scores-and-verification) · [Replies](#replies-to-findings) · [Fixed findings](#fixed-findings) · [Approvals](#approving-pull-requests) · [Repeat runs](#new-commits-and-repeat-runs) · [Description and title](#pr-description-and-title)
- Teach it your rules: [Guidelines](#repository-guidelines-agentsmd) · [Learnings](#team-learnings) · [Cross-file context](#cross-file-context) · [Per-repository config](#per-repository-config)
- Reference: [Configuration files](#configuration-files-and-precedence) · [Environment variables](#environment-variables) · [CLI](#cli-reference) · [Use from another program](#use-from-another-program) · [Bitbucket](#bitbucket-cloud) · [Security](SECURITY.md)

## What a review contains

- **Inline comments** on the changed lines, with severity (🔴 critical · 🟠 major · 🟡 minor · 🔵 nitpick), an explanation, and a **one-click committable suggestion** in GitHub or GitLab syntax.
- **A walkthrough comment**: summary, a *Changes* table grouping related files, estimated review effort, plus details on what was reviewed, skipped and filtered. It is edited in place on every run, not re-posted.
- **Labels** (optional, `labels.mode: suggest|apply` in `.codereview.yaml`, or `--labels`): picks the project's own labels for the change (type, area, bug kind) from those `labels.allow` matches, with a reason each, in a *Suggested labels* line of the walkthrough; `apply` also sets them. It never creates a label, keeps at most one per scope (`type::…`), never touches a label or scope a person set, and removes only labels it added itself that no longer fit. `labels.suggest_only` labels are shown but never set. A re-run on the same commit keeps the same labels; Bitbucket (no PR labels) gets suggestions from the exact names in the patterns. The result JSON has `labels` (`suggested`, `applied`, `removed`, `skipped`) and `labels_usage`.
- **A flow diagram** (optional, `diagram: auto|always` in `.codereview.yaml`, or `--diagram`): a Mermaid sequence diagram of the flow the change adds or alters, in a collapsed *Changed flow* section of the walkthrough. Participants are files and symbols from the diff (or named externals; anything else is marked *inferred*), changed steps are highlighted and steps with findings point to them. The model returns the flow as data and the bot writes the Mermaid, so it always parses and can't carry links or markup. `auto` draws only when the change spans several layers; an incremental review keeps the diagram unless its files changed. `codereview review --diagram-only --post` draws it for the current head from the last review without reviewing again. Its tokens are reported as `diagram_usage`.
- **Incremental reviews**: after a new push only files changed since the last reviewed commit go to the model. Comments already on the PR are recognised and never posted twice.
- **Follow-up on its own comments**: the bot checks a developer's reply against the code and answers in the thread (see [Replies to findings](#replies-to-findings)), and closes the threads of problems a later push fixed (see [Fixed findings](#fixed-findings)).
- **Deleted code too**: it reports what a removal breaks, such as a caller left behind (see [Deleted code](#deleted-code)).
- **Ask**: `codereview ask <PR_URL> "question"` answers questions about a PR using its diff.

## Guardrails

- **Only changed code**: every model comment is checked against the real diff. Comments on untouched lines, unknown files or ranges that span hunks are dropped before posting.
- **Built-in secret scanner**: a deterministic check for AWS, GitHub, GitLab, Slack, Stripe, Google, OpenAI and Anthropic keys, private keys and JWTs in added lines. It works even if the model call fails, and also covers files the model doesn't see (generated files, lockfiles, a PR that is too large; not what `path_filters` exclude). Detected credentials are replaced with `[secret removed]` in everything sent to the model. Put `codereview:allow` on a line to silence an intentional match.
- **Noise control**: review profiles, confidence and severity thresholds, a per-PR comment budget (overflow goes into the summary), and automatic skipping of lockfiles, generated, vendored, minified and binary files.
- **Prompt-injection resistant**: PR content is passed to the model as untrusted data, and the repo's `.codereview.yaml` is read from the **base** commit, so a PR cannot rewrite its own review rules. What the bot posts can't act for it either: a line starting with `/` is escaped (`\/approve`), so GitLab runs no quick action as the bot (`/approve`, `/merge`, `/close`…), and `@mentions` in model-written text don't notify anyone. Code blocks are left as they are. The bot reads back only its own comments (its summary, the state in it, and its inline comments): a participant's comment that copies the bot's markers is ignored. That's the token's user on GitLab and with user tokens; with a GitHub App, the Actions token or a Bitbucket access token, which have no user, a bot account. Set **`CODEREVIEW_STATE_KEY`** (any long random secret, kept the same across runs) and the bot also signs the markers in what it posts, tied to the repository and PR: its signed comments still count after the token changes to another user (a new GitLab project access token is a new user), so it doesn't post its findings again or lose the score history. It reads an earlier user's summary and posts a new one. Nobody without the key can sign, and a signature is only valid on its own PR.
- **Resilient**: provider retries with backoff and `Retry-After`, ordered **fallback models**, large PRs split into token-budgeted batches reviewed in parallel, and partial results when one batch fails.

## Quick start (CLI)

```bash
# Needs Go 1.27 or newer.
git clone https://github.com/waseeldev/Nexus-Code-Review-Gun.git
cd Nexus-Code-Review-Gun
go install ./cmd/codereview

# Pick any provider; the matching API key env var is read automatically.
export CODEREVIEW_MODEL=anthropic:claude-sonnet-5-5   ANTHROPIC_API_KEY=...
# export CODEREVIEW_MODEL=openai:<model>              OPENAI_API_KEY=...
# export CODEREVIEW_MODEL=gemini:<model>              GEMINI_API_KEY=...
# export CODEREVIEW_MODEL=bedrock:<model-id>          AWS_REGION=us-east-1 (+ any AWS credential source)
# export CODEREVIEW_MODEL=ollama:qwen2.5-coder:14b    (local, no key)

codereview config validate                       # check the config without calling a model
codereview ping                                  # check the model and credentials
codereview review --local                        # uncommitted changes
codereview review --local --base origin/main     # your branch vs main
codereview review https://github.com/org/repo/pull/123             # print only (dry run)
codereview review https://gitlab.com/group/proj/-/merge_requests/9 --post
codereview ask https://github.com/org/repo/pull/123 "Is the retry loop safe under cancellation?"
```

Nothing is written to a PR unless you pass `--post`.

Or use the Docker image, whose entrypoint is the `codereview` binary:

```bash
docker run --rm -e CODEREVIEW_MODEL -e ANTHROPIC_API_KEY -e GITHUB_TOKEN \
  ghcr.io/waseeldev/nexus-code-review-gun:0.16.0 review https://github.com/org/repo/pull/123

# local changes: mount the repository at /workspace
docker run --rm -v "$PWD:/workspace" -e CODEREVIEW_MODEL -e ANTHROPIC_API_KEY \
  ghcr.io/waseeldev/nexus-code-review-gun:0.16.0 review --local
```

## How it works

```
 PR diff + description + .codereview.yaml (from the target branch)
   │
   ├─ 1. pick up where the last run stopped (state is kept in the bot's own PR comment)
   ├─ 2. skip lockfiles, generated, vendored and binary files; scan added lines for secrets
   ├─ 3. build token-budgeted batches: small files whole, large ones as excerpts around changes
   ├─ 4. review the batches in parallel (structured output, retries, fallback models)
   ├─ 5. drop every comment that isn't on a line the PR changed
   ├─ 6. verification pass: remove false positives, turn uncertain findings into questions,
   │     check developers' new replies to earlier findings
   └─ 7. with --post: re-read the head (a newer push → post nothing), inline comments,
         walkthrough summary, scores, labels, commit status;
         answer replies in their threads, close the threads of fixed findings
```

The model only proposes findings; the deterministic checks in steps 2 and 5 decide what can be posted.

## Switching providers

Choose the model in order of precedence: `--model` flag, `CODEREVIEW_MODEL` env var, then `model:` in `codereview.yaml`. The value is a **profile name** from the config or a direct **`provider:model`** spec. Only the first colon separates the two, so `bedrock:anthropic.x-v1:0` and `ollama:qwen2.5-coder:14b` work.

```yaml
# codereview.yaml
model: bedrock            # change this line to switch provider
fallback: [openai, local] # tried in order if the active model fails

models:
  bedrock:  { provider: bedrock,   model: <model-or-inference-profile-id>, region: us-east-1 }
  openai:   { provider: openai,    model: <model>, api_key: "${OPENAI_API_KEY}" }
  claude:   { provider: anthropic, model: claude-sonnet-5-5 }
  gemini:   { provider: gemini,    model: <model> }
  local:    { provider: ollama,    model: "qwen2.5-coder:14b", timeout: 10m }
  gateway:  { provider: litellm,   model: <name>, base_url: "https://llm.internal/v1" }
```

| Provider | `provider:` | Credentials | Structured output via |
|---|---|---|---|
| OpenAI | `openai` | `OPENAI_API_KEY` | `response_format: json_schema` |
| Anthropic | `anthropic` | `ANTHROPIC_API_KEY` | forced tool use; a requested tool call on models that reject it (Claude Sonnet 5.5, Opus 5.5) |
| Google Gemini | `gemini` | `GEMINI_API_KEY` / `GOOGLE_API_KEY` | `responseJsonSchema` |
| AWS Bedrock | `bedrock` | AWS default chain (env, SSO, IRSA, instance role), `region` | Converse forced tool (Anthropic, Nova, Mistral Large); schema prompt otherwise |
| Azure OpenAI | `azure` | `AZURE_OPENAI_API_KEY` + `base_url` | `json_schema` |
| Ollama | `ollama` | none (`OLLAMA_BASE_URL`) | `json_object` |
| OpenRouter, Groq, DeepSeek, Mistral, xAI, Together | `openrouter`, `groq`, `deepseek`, `mistral`, `xai`, `together` | `<NAME>_API_KEY` | `json_object` |
| LiteLLM proxy | `litellm` | `LITELLM_API_KEY`, `LITELLM_BASE_URL` | `json_object` |
| Anything OpenAI-compatible (vLLM, LM Studio, TGI, ...) | `openai-compatible` | `base_url`, optional key | schema prompt (set `structured_output` to upgrade) |

Every response is also parsed leniently (fenced or prose-wrapped JSON, and fields that Claude puts inside the text of another field), so weaker models still work. `codereview models` prints the active chain; `codereview ping` tests every model in it.

**Which model reviews best?** `codereview eval --models <a>,<b>` runs the review pipeline (nothing is posted) over a bundled benchmark of diffs with known bugs and clean diffs, and reports recall, precision, false positives, tokens, latency and structured-output failures per model. Add cases from your own repositories with `--cases DIR`, and run it before and after a prompt or model change. Results and the case format are in [docs/tested-models.md](docs/tested-models.md).

**Adding a provider** means implementing `llm.Client` (`Name`, `Complete`) and calling `llm.Register("name", factory)`. See [`internal/llm`](internal/llm).

## Run in CI

**GitHub Actions**: see [`examples/github-workflow.yml`](examples/github-workflow.yml).

```yaml
- uses: waseeldev/Nexus-Code-Review-Gun@v0.16.0
  with:
    model: anthropic:claude-sonnet-5-5
    fail-on: critical          # optional gate
  env:
    ANTHROPIC_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}
```

**GitLab CI**: see [`examples/gitlab-ci.yml`](examples/gitlab-ci.yml). The MR is detected from `CI_*` variables; set `GITLAB_TOKEN` (`api` scope; a project access token with the Developer role, so that the bot can close threads) and your provider key as masked variables.

**Bitbucket Pipelines**: see [`examples/bitbucket-pipelines.yml`](examples/bitbucket-pipelines.yml). The PR is detected from `BITBUCKET_PR_ID`, `BITBUCKET_WORKSPACE` and `BITBUCKET_REPO_SLUG`.

`--auto` applies the repo's `auto_review` rules (drafts, title keywords, base branches). `--fail-on <severity>` (or `fail_on` in the config) exits with code 3 so you can gate merges. Findings from earlier reviews count until the code changes, a reply shows they are wrong or (GitLab) a person resolves their thread, so just running the job again doesn't pass the gate. `--min-score 80` exits with code 3 when the Quality, Security or Maintainability score is below 80, and with code 1 when the change can't be scored (the review failed in part, or the change is too large). Dismissed findings still count towards the scores, so resolving a thread doesn't lift this gate. Runs skipped by `auto_review` (drafts, for example) pass it: set `auto_review.drafts: true` when you gate merges. `--format sarif` produces output for code-scanning dashboards.

### Block merging on the result

By default a review only advises. To stop a merge when a score is below 80 or a critical problem is open, let the job fail. A complete GitLab job:

```yaml
ai-code-review:
  stage: test
  image:
    name: ghcr.io/waseeldev/nexus-code-review-gun:0.16.0
    entrypoint: [""]
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  variables:
    CODEREVIEW_MODEL: "anthropic:claude-sonnet-5-5"
    # GITLAB_TOKEN and ANTHROPIC_API_KEY: masked CI/CD variables
  script:
    - codereview review --auto --post --min-score 80 --fail-on critical --format markdown --output review.md
  artifacts:
    when: always
    paths: [review.md]
  allow_failure: false
```

Then make the code host insist on it, or people can merge anyway:

- **GitLab**: Settings → Merge requests → tick *Pipelines must succeed*.
- **GitHub**: Settings → Branches (or Rules) → require the review's status check. The action has `fail-on`; for `--min-score`, run the CLI in a step of your own.

When the job fails, fix the finding and push, or [reply to it](#replies-to-findings) when it is wrong and run the job again.

### Tips for CI

- **Keep it advisory.** The GitLab example sets `allow_failure: true` so a provider outage never blocks a pipeline. Add `--fail-on critical` only when you want the review to gate merges.
- **Drafts are skipped** with `--auto` unless `auto_review.drafts: true`. So are closed PRs and commits that were already reviewed.
- **Self-managed GitLab** is detected from `CI_SERVER_URL` (or `GITLAB_URL`). `GITLAB_TOKEN` is sent only to that host (or gitlab.com when neither is set), and `GITHUB_TOKEN` only to `GITHUB_API_URL` (`https://<host>/api/v3` for GitHub Enterprise Server; set inside GitHub Actions): a PR URL on any other host is refused rather than handed the token, and the code host clients refuse redirects to another host. If it uses a private CA, add the CA to the image or point `SSL_CERT_FILE` at it. As a last resort, set `skip_tls_verify` for that instance in `codereview.yaml`:

  ```yaml
  gitlab:
    - base_url: https://gitlab.internal.example.com
      token: ${GITLAB_TOKEN}
      skip_tls_verify: true   # only for self-signed certificates you can't install
  ```

## Use from another program

The CLI is designed to be driven by other programs, such as a scheduler. Its flags, environment variables, JSON output and exit codes are the interface; the Go packages are not, apart from `pkg/vcs` and `pkg/diff`:

| Input | How |
|---|---|
| Which PR | the URL argument, or detected from GitHub Actions, GitLab CI or Bitbucket Pipelines variables |
| Engine config | `--config codereview.yaml`, or the YAML itself in `CODEREVIEW_CONFIG_YAML` (model profiles, limits; reference keys with `api_key_env`). Lookup order: `--config`, `$CODEREVIEW_CONFIG` (a path), `$CODEREVIEW_CONFIG_YAML`, then `./codereview.yaml`; a file in the working directory never replaces the env var. See [Configuration files and precedence](#configuration-files-and-precedence) |
| Checking input | `codereview config validate [--format json]`: rejects unknown keys, unknown providers, unresolvable models and invalid `CODEREVIEW_OVERRIDES`, without calling a model. Exit `1` when invalid |
| Secrets | environment only: provider keys, `GITHUB_TOKEN`, `GITLAB_TOKEN` |
| Per-repo admin settings | `CODEREVIEW_OVERRIDES` JSON: `profile`, `max_comments`, `min_severity`, `model`, `auto_review`, `drafts`, `instructions`, `diagram`, `labels`, `learnings`. They win over the repository's `.codereview.yaml`; CLI flags win over them |
| Output | `--format json`: the full result (findings, summary, usage, `model` and the review `profile`; each finding has its `body`, `suggestion`, the verifier's `verdict` and `verdict_reason`, `preexisting` for a problem older than the change, `"side": "old"` when its lines are those of a deleted file, and with `--post` the `url` of its inline comment), plus `posted`, `rejected` and `pr_url`, and with `--approve` also `approval` and `approval_reason`; `"stale": true` and `current_head_sha` when a newer commit was pushed during the review (see [Pushes during a review](#pushes-during-a-review)); `{"skipped": true, "skip_reason": ...}` when skipped |
| Logs | stderr |
| Exit code | `0` success, `1` error, `3` a finding met `--fail-on` (or the config's `fail_on`), or a score is below `--min-score` |

The summary footer lists the `@bot` chat commands (`@bot review`, `@bot full review`, `@bot help`, `@bot <question>`) only with `review.commands: true` in the operator config. Set it when a webhook service answers them; the CLI runs once and can't. A repository's `.codereview.yaml` can't set it. Before 0.9 this was the `--commands` flag, which is removed.

## Scores and verification

Every review rates the change from **1 to 100** on **Quality**, **Security** and **Maintainability**. The scores appear in the summary, the CLI output and the JSON result. They're tied to the findings that remain after verification (new, beyond `max_comments`, already commented on, or carried over from an earlier review): each score stays within the band its worst finding in that dimension allows.

| Worst finding in the dimension | Score range |
|---|---|
| none (or only nitpicks and questions) | 85–100 |
| minor | 55–88 |
| major | 30–70 |
| critical | 1–40 |

The summary says what every score below 80 rests on, for example `Security 62: 1 major (1 not posted inline, over max_comments)`, with the model's reason when it gave one. The JSON result has the same in `score_basis` (findings by severity and where they are, per score) and counts this review's new findings by severity in `severity_mix` (`critical`, `major`, `minor`, `nitpick`, `question`), so operators can spot a model that inflates severities. The reviewer and the verifier are both given examples of each severity and told to pick the lower one when unsure.

The walkthrough step gives the scores. A field the model gets wrong there (a string where a list belongs, say) is ignored and the rest kept. If the walkthrough fails or gives no scores, the review has **no scores** rather than guessed ones: the JSON result leaves `scores` out and says why in `scores_note`, labels are left as they are, and the previous review's scores are kept for the next one to anchor to.

**Prompt caching**: when a review needs more model calls than `review.concurrency` allows at once, the part every call repeats (instructions, guidelines, PR description, file list) is cached on Anthropic and on Claude in Bedrock, so later calls pay the much lower cache-read price for it. The first call then runs alone, to fill the cache. Smaller reviews don't cache, because writing a cache costs extra. A lower `concurrency` caches sooner but takes longer. OpenAI and Gemini cache repeated prompts on their own.

A model answer cut off at its output limit (`max_tokens`; reasoning models and large batches hit it most) is not taken as a complete review. The call is sent again with twice the limit, up to the model's `max_tokens_cap` (default twice `max_tokens`); a review batch still cut off is split in two and each half reviewed again. The walkthrough uses the model's `max_tokens` instead of a fixed 4,096. The JSON result lists every model call with its `stop_reason` in `llm_calls`, and each cut-off answer, with what was done about it, in `truncated` (also shown in the summary's details), so you can tune `max_tokens` and `review.batch_tokens`.

With `--post --score-labels` the scores are also set as labels on the PR/MR, replacing earlier scores:
- GitLab: scoped labels, `Quality Score::85`;
- GitHub: `Quality Score: 85`.

Colours follow the score: green 80+, orange 50–79, red below 50.

**Scores are anchored to the previous review** (`review.anchor_scores`, on by default), so they don't swing between runs when nothing material changed. Each review keeps the last scores, the commit they were given at and the findings then open, in its summary comment. The next review shows them to the model, which keeps each score unless the update changes it and says why when it does. Then, in code:
- a change of less than 5 points keeps the previous score;
- a score drops only when its dimension has an open finding;
- a score rises only when its dimension has fewer open findings than before (or none), or the model explains why and nothing in that dimension was dismissed or left unchecked;
- the caps and floors from the findings below still win.

**Only fixed findings raise a score.** Each summary also keeps the open findings and a hash of the code each one points at. The next review sorts every earlier finding it doesn't report again:
- **fixed**: the code at it changed or its file is gone;
- **dismissed**: the code is unchanged and its thread was resolved. Resolving a thread without changing the code doesn't clear the finding;
- **still open**: it was reported again, or its code is unchanged and its thread is open. An incremental review doesn't look at files the push didn't touch;
- **answered**: a developer's reply showed that the finding was wrong (see [Replies to findings](#replies-to-findings)). It no longer counts.

Dismissed and still-open findings keep counting towards the scores and their caps, though they aren't posted again. The summary says `Earlier findings: 2 fixed, 1 dismissed, 0 still open.` and lists the dismissed ones. A score that rises gives the count, for example `Security 55 → 95 (1 finding(s) fixed)`. The JSON result has `previous_findings` with `fixed`, `dismissed`, `answered` and `still_open`, and the fixed and dismissed findings. Resolved threads are known on GitLab only; on GitHub and Bitbucket an unfixed finding counts as still open. Moved or re-indented code still counts as unchanged. Summaries written before this version have no findings kept, so their next review works as before.

Reviewing the same commit again gives the same scores. The summary shows what moved and why, for example `Since the last review: Quality 82 → 76 (new major finding in auth.go)`. `--full` scores from scratch, and so does `review.anchor_scores: false`. Summaries written before this version are anchored to the scores table they show.

**Old problems don't lower a score.** When a change only renames, moves or reformats code that already had a problem, the author shouldn't pay for it. The verifier must quote the removed line that had the same problem, and the bot checks that the line really was removed there. The finding is still posted, with a note, and still counts for `--fail-on` and approvals; only the scores leave it out. A fix that falls short is not an old problem.

### Replies to findings

Answer a comment in its thread when it is wrong, and say why ("`stepOnce` returns early for nil"). The next review checks the reply against the code: the finding's file, the diff, and the places where the repository has the names the reply uses. That is one call to the verifier's model per file with replies, for at most 10 findings.

- The finding is dropped only when the model is at least 80% sure and quotes a line of code that proves the reply right. It then stops counting towards the scores, `--fail-on` and approvals.
- A reply without a reason ("will fix later"), a wrong one, or one the code can't confirm changes nothing. Replies of one or two words ("done") are not checked or answered.
- A reply never clears a major or critical security finding, nor, with `verify_can_drop: minor`, any other major or critical one.
- With `--post` the bot answers in the thread, once per new reply: it closes the thread when the finding is dropped, or says why the finding stays. The summary lists the answers too; the JSON result has them in `reply_checks`.

No push is needed: run the job again. With `--auto --post`, a commit that was already reviewed is only looked at again for new replies: the code isn't reviewed a second time, and the summary, scores and status change only when a finding is dropped. A reply doesn't start the job by itself, since the bot has no server. Replies by the account whose token the bot uses are taken for the bot's own, so give the bot its own account or a project token. Turned off together with `review.verify: false`.

### Fixed findings

With `--post`, when the code at a finding changed and a complete new review of its file no longer finds the problem, the bot says so in the thread and closes it. Threads of other findings, and all threads after a review that partly failed, are left alone. If the problem comes back later, it is posted again. The bot judges by what the model finds, so reopen a thread that was closed too early.

Closing threads needs the Developer role on GitLab. On GitHub the token must be allowed to resolve review threads. Without that, the bot still answers, and logs a warning.

### Verification pass

A second, skeptical **verification pass** (`review.verify`, on by default; one extra model call per batch of files, also when `verify_can_add` is on and there are no findings) checks every finding against the code and the PR description. A different model catches more of the reviewer's mistakes: set `review.verify_model` or pass `--verify-model`. The verifier classifies each finding as confirmed, false positive, **speculative** (only a problem if the code changed later, e.g. "injection" through a constant) or a question for the author. By default (`review.verify_can_drop: confident`) it removes minor findings it disputes, and major or critical ones that are speculative or that it is at least 80% sure are false; other disputed findings are posted as questions with its reason. `minor` keeps every disputed major finding as a question; `all` drops anything disputed. Every removal is listed in the summary. The verifier doesn't add findings of its own unless `review.verify_can_add: true`: its additions would go unverified, and in testing one was a false "command injection". The pass:
- it removes false positives;
- it turns findings that depend on data or configuration into **❓ questions** for the author;
- with `verify_can_add`, it may add a clearly missed major issue, which still has to pass the same diff validation.

When the review can search the code (see [Cross-file context](#cross-file-context)), the verifier is also told which function and class names in a finding are nowhere in the repository, and which files it names are used by nothing else. Findings that rest on code that doesn't exist, or on a file nobody loads, can so be removed. This adds no model call.

The summary reports what the pass changed.

**To spend less**, review with a cheap or local model and verify with a strong one. The strong model then reads only the files that have findings. It can't find what the cheap model missed, so compare both setups with `codereview eval` first:

```yaml
model: ollama:qwen2.5-coder:14b
review:
  verify_model: anthropic:claude-sonnet-5-5
```

Models vary from run to run. `review.passes: 2` (or 3) reviews each batch independently that many times and keeps the union of the findings, merged and then verified, at the cost of one more reviewer call per batch per pass. Findings already posted by an earlier run go through verification again too, so a speculative one cannot keep lowering the scores. Scores follow the remaining findings: a dimension stays within the band of its worst remaining issue (see above), so questions and findings the verifier removed never pull a score down. The reviewer is told to ask (not accuse) when a change loosens a check, saying what now passes that used to fail, and to back every security finding with input an attacker controls in the current code.

## Approving pull requests

With `--post --approve` the bot approves the PR/MR when the review passes its rule, as the token's user (or the GitHub App). The rule is set in the operator config:

```yaml
review:
  approve:
    enabled: true     # approve on every posting run; --approve=false turns it off for one run
    block: major
    min_score: 0
    min_security_score: 50
    withdraw: true
```

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `false` | Approve without passing `--approve`. Either way, approval needs `--post`. |
| `block` | `major` | A finding at or above this severity blocks approval: `critical`, `major`, `minor`, `nitpick`, or `none` to approve whatever the review found. New findings, ones beyond `max_comments` and ones still present from an earlier review all count; questions never do. |
| `min_score` | `0` | Also need every score at least this high (1 to 100); `0` ignores the scores. |
| `min_security_score` | `50` | Also need the Security score at least this high, even when no finding blocks (`block: none` included); `0` turns it off. With no score check at all, `codereview config validate` warns. |
| `withdraw` | `true` | When a later review doesn't pass, withdraw the bot's earlier approval. `false` leaves it, and the code host's own rules (for example "reset approvals on push") decide. |

`--approve` with no `review.approve` uses these defaults. `review.approve` is read from the operator config only. An `approve:` key in a repository's `.codereview.yaml` is ignored, with a warning in the log, so whoever controls the bot's token also controls what it approves.

> **Upgrading from 0.8 or earlier:** `--approve-block`, `--approve-min-score` and `--approve-withdraw` were removed. Move their values to `review.approve.block`, `min_score` and `withdraw`.

A review that can't decide (part of it failed, the change is too large, or nothing was reviewed) of a **new commit** withdraws the bot's earlier approval too, so an approval never carries over to code that wasn't fully reviewed; with `withdraw: false` it is left as it is. A re-review of the same commit that can't decide leaves an approval of that commit in place. A blocking finding withdraws it either way. **Files the review skipped count as unreviewed** and keep the bot from approving: binary files, deleted code over the limit (see [Deleted code](#deleted-code)), diffs too large for the code host's API, files with a generated-code header and the default ignores (lockfiles, `*_generated.go`, `*.pb.go`, `*.min.js`, vendored code…). The PR's author controls those files, so a change could hide there. The approval reason lists them (`2 changed file(s) weren't reviewed: …`). Files the base branch's own `path_filters` exclude, and pure renames, don't count; exclude what you accept unreviewed there, for example `path_filters: ["!**/package-lock.json"]`. The JSON result says what happened in `approval`: `approved`, `already_approved`, `withdrawn`, `not_approved`, `unchanged`, `failed` (the code host refused; the review is still posted) or `stale` (a newer commit was pushed during the review, so its own review decides), with `approval_reason`.

On each code host:
- **GitLab:** approves as the token's user and unapproves the same way. The user must be allowed to approve (and can't approve a merge request it authored).
- **GitHub:** an approving review on the current commit, marked so the bot finds it again; withdrawing dismisses it. Dismissing needs write access, and branch protection can limit who may dismiss reviews.
- **Bitbucket:** approves as the token's account.

## Bitbucket Cloud

Review `https://bitbucket.org/<workspace>/<repo>/pull-requests/<id>` like any other PR. Two kinds of credential work:
- a **repository, project or workspace access token** in `BITBUCKET_TOKEN`, with Pull requests: Write and Repositories: Read;
- an **Atlassian API token** in `BITBUCKET_API_TOKEN`, with your account email in `BITBUCKET_EMAIL`. (Atlassian is retiring app passwords.)

The differences from GitHub and GitLab:
- Bitbucket has no PR labels, so `--score-labels` is skipped. The scores still appear in the summary and in the build status.
- There are no comment reactions.
- Suggestions are shown as a "Suggested change" code block, since there's no one-click apply.
- `--commit-status` sets a Bitbucket **build status** (`codereview`).
- Bitbucket's Markdown has no HTML, so the bot's hidden markers are written as invisible link references and collapsible sections as bold headings.

Bitbucket Data Center (self-hosted) uses a different API and isn't supported yet.

## New commits and repeat runs

The bot keeps its state **on the PR itself**, so a fresh CI job needs no database:

- **The summary comment records the reviewed commit,** visibly ("Commit: `a2ebf75e`") and in a hidden marker (`<!-- codereview:reviewed_sha=... -->`), together with the per-file summaries.
- **On a new push** only files changed since that commit are reviewed; a force-push, or a push too large for the code host to list in full, falls back to a full review. A commit is recorded only when all of it was reviewed: after a failed batch or a PR over `max_files`, the next run starts from the last complete review. With `--auto`, a commit that was already reviewed is skipped.
- **Closed or merged PRs are not reviewed with `--auto`** (a pipeline can run after the MR was closed). Run without `--auto` to review one anyway.
- **When nothing was reviewed** (too many files, or no new reviewable changes), the summary comment says why and the PR description is left alone.
- **Findings already on the PR are never posted twice,** even when the model words them differently on a later run. The bot matches each new finding against its existing comments by file, nearby line and topic, not just an exact fingerprint. Repeats still count towards the scores, so a re-run doesn't inflate them. Two phrasings of the same problem within one run are merged. The summary comment, the description block and the score labels are all edited in place.
- **With `--commit-status`,** each reviewed commit also gets a `codereview` status in the MR/PR commit list and checks: *running* during the review, then *success* ("Reviewed: 2 comments · Quality 60 · Security 100 · Maintainability 72") or *failed*. GitHub Actions needs `statuses: write` for this.
- <a id="pushes-during-a-review"></a>**Pushes during a review:** with `--post`, the bot reads the PR's head again just before posting. If a newer commit landed while the model ran, it posts nothing (no comments, summary, description, labels or approval), since the review is of an outdated commit and the new commit gets its own review. Its commit status becomes *canceled* (*error* on GitHub, *stopped* on Bitbucket), and the JSON result still has the findings with `"stale": true`, `head_sha` (the reviewed commit) and `current_head_sha`. If the push lands after the comments are posted but before approving, the approval is left alone (`approval: "stale"`).

Commit messages are never changed: changing one rewrites history (a new SHA and a force-push).

## PR description and title

The bot uses the same conventions and `.codereview.yaml` keys as CodeRabbit, and it never rewrites the author's text:

| Key | Default | Effect (with `--post`) |
|---|---|---|
| `high_level_summary` | `true` | Appends a "Summary by codereview" block (release-notes style highlights) to the PR description and replaces it on later runs. |
| `high_level_summary_placeholder` | `@codereview summary` | Put it in the description to choose where the block goes; it works even when `high_level_summary` is false. |
| `high_level_summary_instructions` | | How to write the summary. |
| `auto_title_placeholder` | `@codereview` | Put it in the PR title to have it replaced with a generated Conventional Commits title. Titles are never changed otherwise. |
| `auto_title_instructions` | | How to write the title. |

The bot's name in these placeholders and in the summary's command hints is `bot_name` from `codereview.yaml`. When it is not set, the bot uses the user its token belongs to (for example `@gitlab-bot`), so the code host autocompletes and notifies the real account. It falls back to `@codereview` when the token has no user (GitHub App installation tokens, Bitbucket repository access tokens): set `bot_name` there, for a GitHub App to its slug. Placeholders follow the name, e.g. `@gitlab-bot summary`.

When the title or description doesn't match the code, the summary comment shows a **📝 Description check** with what's wrong or missing, plus a suggested title. The PR is read again just before editing, so edits made during the review are kept.

## Repository guidelines (`AGENTS.md`)

The reviewer reads your project's guideline files **from the target branch** and checks changes against them, naming the rule a comment relies on:

- `AGENTS.md`, `CLAUDE.md`, `.github/copilot-instructions.md` and `.cursorrules` at the repository root;
- nested `AGENTS.md` files in the changed files' folders. Each applies only to files below it, nearest folder first.

They're size-capped (about 6k tokens), and reading them from the target branch means a PR can't rewrite the rules it's reviewed against. Configure or disable them in `.codereview.yaml` under `guidelines:`.

## Team learnings

Learnings are decisions your team made in earlier reviews ("account numbers are compared without leading zeros on purpose"). The reviewer follows them and the verifier treats a finding that contradicts one as a false positive. Put them in `.codereview.yaml` (target branch):

```yaml
learnings:
  - text: Account numbers are compared without leading zeros on purpose.
  - text: Controllers under Legacy are frozen; do not suggest refactors.
    path: "api/app/Http/Controllers/Legacy/**"
```

or pass them in `CODEREVIEW_OVERRIDES` (`"learnings": [{"text": "...", "path": "..."}]`, at most 100, 600 characters each), for example to share learnings across repositories. `codereview learn` turns a human reply to a review comment into a learning: it reads `{"repo","path","finding","reply","author","existing"}` as JSON on stdin and prints `{"learning": true|false, "text", "path", "reason"}`.

## Context for large files

Files up to `review.full_file_max_lines` (800) are sent whole, except for blocks of 15 or more lines that the diff already shows (for a new file, the diff is the whole file). Larger files are sent as numbered excerpts of `review.context_lines` (60) lines around each change, so the model sees nearby definitions instead of a bare hunk.

## Cross-file context

Many bugs live in files the PR doesn't touch: a changed signature or return value whose callers weren't updated, or a call into code whose contract the change gets wrong. So the reviewer and the verifier also get related code from other files, within the token budget:

- **callers**: call sites (with their surrounding function) of the functions, methods and types the change defines or edits, up to `review.cross_file.max_call_sites` (3) each, from different files first and non-test code first;
- **definitions**: the functions the added lines call that are defined elsewhere (or in the same file, when it is too long to be sent whole), with their doc comment and body;
- **leftovers**: when the change replaces a call or a quoted text, or deletes a file, up to 4 places that still have the old one, so a place that was missed can be reported on the changed line. A name or text found in more than 20 places is left out.

Symbols are found with patterns for Go, Python, JavaScript/TypeScript, Java, Kotlin, C#, Rust, Ruby and PHP and looked up with `git grep`, so this needs a git checkout that has the PR's head commit: `review --local` uses the repository, and other reviews use the working directory when it has that commit (or else the base commit, leaving out files the PR changes). GitLab CI and Bitbucket Pipelines jobs run in such a checkout. The GitHub Action installs the CLI without a checkout; to get cross-file context there, add `actions/checkout` with `ref: ${{ github.event.pull_request.head.sha }}` before it, and give the action its config through `config:` or `CODEREVIEW_CONFIG_YAML`, never a `codereview.yaml` in the checkout. Without a checkout the review runs as before, and the JSON result's `cross_file.note` says why.

Python functions named by dotted path in a string count too, as in Frappe's `hooks.py` (`"myapp.events.on_submit"`) and `frappe.call({method: "myapp.api.send"})`: the path must match the file. Only the reviewed repository is searched, so code in `apps/frappe` or `apps/erpnext` isn't found; state your Frappe version in `AGENTS.md`.

Names too generic to tell their uses apart (more than 200 matches, more than two definitions, or common names such as `Get` and `String`) are skipped, and so are paths excluded by `path_filters` or ignored by default (vendored, generated). Lines that look like credentials are hidden. Up to `max_symbols` (16) symbols are looked up per review, and each prompt gets at most `max_tokens` (6000) of related code, never taking a batch past `batch_tokens`. The JSON result's `cross_file` reports where symbols were looked up and how many call sites, definitions and leftovers were found. Turn it off with `review.cross_file.enabled: false`.

### Deleted code

Deleted files and changes that only delete lines are reviewed too: the question is what the removal breaks or weakens (a caller left behind, a lost check), not what was wrong with the old code. Comments on a deleted file go on its removed lines. To keep large clean-ups affordable, these files get only the places that other files leave under `max_files`, and at most three batches of tokens; the rest are listed as skipped, and keep the bot from approving. Use `path_filters` to leave folders out.

### Changes split across files of the same PR

A large PR is reviewed in several batches, so a finding can say something is missing (a route not registered, a function not defined, a migration not added) when another file of the same PR adds it. Three checks catch that:

- files whose added lines reference each other (one defines a function or class another names, or both use the same path or URI literal) go in the same batch when they fit `batch_tokens`, and when a review needs more than one batch, every batch lists all changed files;
- the verification pass gets the summary of every changed file and, for each finding, the added lines of other changed files that name its identifiers, paths or URIs, and treats a "missing" claim that one of them disproves as a false positive;
- a "missing" finding the verification pass did not judge (verification off or failed, or a finding it added) whose identifier another changed file adds is posted as a question that points at that file. The JSON result's `cross_checked` counts them.

None of this needs a checkout or configuration.

## Configuration files and precedence

There are two config files, and both are optional.

| | Operator config: `codereview.yaml` | Repository config: `.codereview.yaml` |
|---|---|---|
| Where | wherever the bot runs (see the lookup order below) | committed to the repository, read from the PR's **base** commit |
| Holds | models and keys, code hosts, engine tuning (`review:`), `review.approve`, `review.commands`, and `review.defaults`: the review settings every repository starts from | review settings only: profile, instructions, path rules, labels, diagram, `auto_review`, `score_labels`, `commit_status`, `fail_on`… |
| Set by | whoever runs the bot (you, CI, or another program) | the repository's maintainers |

The operator config is read from the first of:
1. `--config <path>`;
2. `$CODEREVIEW_CONFIG` (a path);
3. `$CODEREVIEW_CONFIG_YAML` (the YAML itself, for programs that run the CLI);
4. `./codereview.yaml` or `./codereview.yml` in the working directory. It is ignored, with a warning, in CI and when `review` (without `--local`) or `ask` finds it committed to the git checkout, because a PR could have added it (an untracked or git-ignored file is used): pass `--config ./codereview.yaml`, or set `CODEREVIEW_ALLOW_CWD_CONFIG=true` if you trust the directory.

A review setting is resolved from lowest to highest: built-in defaults, `review.defaults` in the operator config, the repository's `.codereview.yaml`, `CODEREVIEW_OVERRIDES`, then CLI flags. A flag you pass always wins, including `--approve=false`, `--score-labels=false` and `--fail-on none`.

The operator keeps control of a few things:
- `review.approve` and `review.commands` are operator-only. In `.codereview.yaml` they are ignored, with a warning.
- A repository's `fail_on` can only be stricter than the operator's.
- A repository's `model` is used only when the operator sets `allow_repo_model: true`.
- `instructions`, `path_instructions` and `path_filters` add up across levels instead of replacing each other.

Every key, with its default and the file it belongs in, is in the configuration reference, [docs/configuration.html](docs/configuration.html) (open it in a browser from your clone).

### Environment variables

| Variable | Meaning |
|---|---|
| `CODEREVIEW_MODEL`, `CODEREVIEW_FALLBACK` | the model and its fallbacks; they win over the config file |
| `CODEREVIEW_CONFIG`, `CODEREVIEW_CONFIG_YAML` | the operator config: a path, or the YAML itself |
| `CODEREVIEW_OVERRIDES` | settings for one repository, as JSON (see [Use from another program](#use-from-another-program)) |
| `CODEREVIEW_STATE_KEY` | a long random secret, the same on every run: the bot signs what it posts (see [Guardrails](#guardrails)) |
| `CODEREVIEW_ALLOW_CWD_CONFIG` | `true`: trust a `codereview.yaml` in the working directory, also in CI |
| `GITHUB_TOKEN`, `GITHUB_API_URL` | GitHub token, and the API address for GitHub Enterprise Server |
| `GITLAB_TOKEN`, `GITLAB_URL` | GitLab token, and your own GitLab's address (in GitLab CI, `CI_SERVER_URL` is used) |
| `BITBUCKET_TOKEN`, or `BITBUCKET_EMAIL` and `BITBUCKET_API_TOKEN` | Bitbucket Cloud access |
| `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, `OPENROUTER_API_KEY`… | the provider's key (see [Switching providers](#switching-providers)) |

## Per-repository config

Commit [`.codereview.yaml`](examples/.codereview.yaml) to the default branch (for Frappe and ERPNext apps, start from [`frappe.codereview.yaml`](examples/frappe.codereview.yaml)):

```yaml
profile: balanced              # chill | balanced | assertive
instructions: |
  Flag fmt.Println outside tests; we use log/slog.
path_instructions:
  - path: "migrations/**"
    instructions: Migrations must be reversible.
path_filters: ["!docs/**"]
max_comments: 20
auto_review:
  drafts: false
  base_branches: ["main", "release/*"]
  ignore_title_keywords: ["WIP", "[skip review]"]
score_labels: true             # as --score-labels (with --post)
commit_status: true            # as --commit-status (with --post)
fail_on: major                 # as --fail-on: exit 3 at this severity or above
```

`score_labels`, `commit_status` and `fail_on` also work under `review.defaults` in the operator config. A flag that is given wins (`--score-labels=false`, `--fail-on none`). Without `--post`, `score_labels` and `commit_status` from a config are skipped quietly, so one config serves dry runs and posting runs. A repository can set `fail_on` where the operator has none, and otherwise only make it stricter: a looser value or `none` is ignored, with a warning. Approvals can't be set here (see [Approving pull requests](#approving-pull-requests)).

### Review profiles

| Profile | Reports |
|---|---|
| `chill` | Likely bugs, security problems, data loss and serious performance issues only. No style or naming points. |
| `balanced` (default) | Bugs, security and performance, plus maintainability problems that will clearly cause trouble. Skips pure style preferences. |
| `assertive` | Everything above, plus readability, naming, missing tests and documentation gaps. Small polish items are marked as nitpicks. |

Set it in `.codereview.yaml` or with `--profile`. The profile also sets the default minimum severity and confidence for posted comments.

## CLI reference

| Command | Purpose |
|---|---|
| `review [URL]` | Review one PR/MR. Flags: `--local`, `--dir`, `--base`, `--post`, `--full`, `--auto`, `--format text\|markdown\|json\|sarif`, `--output`, `--fail-on`, `--min-score`, `--profile`, `--max-comments`, `--min-severity`, `--score-labels`, `--commit-status`, `--approve`, `--verify-model`, `--diagram`, `--labels`, `--diagram-only` |
| `ask URL "question"` | Answer a question about a PR (`--post` to reply on it) |
| `models` | List providers, profiles and the active chain |
| `ping` | Test each model in the chain |
| `eval` | Measure review quality per model on a benchmark of known bugs: recall, precision, tokens, latency, JSON failures. Flags: `--models`, `--cases`, `--case`, `--builtin`, `--runs`, `--profile`, `--verify-model`, `--line-slack`, `--concurrency`, `--format text\|markdown\|json`, `--output`, `--from`, `--list`. See [docs/tested-models.md](docs/tested-models.md) |
| `learn` | Turn a reply to a review comment into a team learning (JSON on stdin) |
| `config validate` | Check the config strictly (unknown keys, providers, model chain, verify model) and `CODEREVIEW_OVERRIDES`; `--format json` for programs |
| `version` | Print version |

Common flags: `--config`, `--model`, `--verbose`.

## Troubleshooting

`codereview config validate` checks the config and `codereview ping` checks the model and its key, both without a pull request. `--verbose` logs more.

| What you see | What to do |
|---|---|
| `API key missing: set …` | The variable isn't set where the bot runs. In GitLab, a *protected* variable exists only on protected branches, so merge requests don't get it: untick *Protect variable*. |
| `HTTP 401` | The key or token is wrong, expired, or belongs to another provider. |
| `HTTP 402` (OpenRouter) | Not enough credit for the largest answer the request allows. Add credit, or set a lower `max_tokens` for the model. |
| `HTTP 429` | The provider's rate limit. The bot tries again by itself; if that isn't enough, lower `review.concurrency` or add a `fallback` model. |
| `no GitLab config for host …`, `… isn't the configured GitHub` | The token is sent only to a host you name: set `GITLAB_URL` or `GITHUB_API_URL`. |
| `changes 163 reviewable files, above the limit of 150` | Split the change, leave folders out with `path_filters`, or raise `review.max_files` in the operator config. |
| `review skipped` in the log | The `reason` next to it says why. With `--auto`, drafts, closed PRs, other base branches and commits already reviewed are skipped; run without `--auto` to review one anyway. |
| Nothing is posted | `--post` is missing, or a newer commit was pushed during the review and gets its own. |
| Nothing found in other files | The JSON result's `cross_file.note` says why, often a missing checkout (see [Cross-file context](#cross-file-context)). |
| Fixed threads stay open | The token may not close threads: on GitLab it needs the Developer role. |
| Old findings are posted again | The token now belongs to another user. Set `CODEREVIEW_STATE_KEY` before the next change. |
| `ignoring operator config in working directory` | A `codereview.yaml` that a PR could have changed isn't trusted: pass it with `--config`. |
| Exit code `3` | The gate worked: a finding met `--fail-on`, or a score is below `--min-score`. |
| Exit code `1` with `--min-score: …` | Part of the change could not be reviewed or scored. The log says why; run the job again. |

## Development

```bash
make build    # bin/codereview
make test     # go test -race ./... (needs a C compiler; without one: go test ./...)
make lint
```

Every push to `main` and every pull request runs the linter, the tests, a race test, a check for known vulnerabilities and CodeQL. Pushing a `v*` tag publishes the image, the release page and binaries for Linux, macOS and Windows (from the first release after 0.16.0); the steps are in [CONTRIBUTING.md](CONTRIBUTING.md#making-a-release).

Architecture and contributor notes are in [AGENTS.md](AGENTS.md); planned work is in [ROADMAP.md](ROADMAP.md).

## Contributing

- **Contributions:** see [CONTRIBUTING.md](CONTRIBUTING.md) for pull requests and issues.
- **Code of Conduct:** [Divmora Code of Conduct](https://github.com/divmora/.github/blob/main/CODE_OF_CONDUCT.md), inherited from the original project.
- **Security:** report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## License

Licensed under the **Apache License, Version 2.0**. It is free to use, modify and run in any environment, including commercial and production use, with no commercial license required. See [LICENSE](LICENSE).

Original work by [DIVMORA Technologies](https://github.com/divmora/code-review-bot), with changes by the maintainers of this repository.
