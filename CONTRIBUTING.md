# Contributing

Thanks for helping improve Nexus Code Review Gun. Bug reports, provider additions and docs fixes are all welcome.

## Prerequisites

- Go 1.27+
- git (used by `review --local` and its tests)
- A C compiler (optional, for the race test in `make test`; without one, run `go test ./...`)
- Docker (optional, for image builds)

## Workflow

```bash
git clone https://github.com/waseeldev/Nexus-Code-Review-Gun.git
cd Nexus-Code-Review-Gun
make build        # bin/codereview
make test         # go test -race ./...  (no network or credentials needed)
make lint
```

Try a real review against your own provider:

```bash
export CODEREVIEW_MODEL=ollama:qwen2.5-coder:14b   # or any provider:model
./bin/codereview ping
./bin/codereview review --local
```

## Pull requests

1. Branch from `main`.
2. Keep changes focused; add or update tests (see the `httptest` patterns in `internal/llm` and `internal/app`).
3. Update `README.md`, `examples/` and `AGENTS.md` when behaviour, flags or config keys change.
4. Use a [Conventional Commits](https://www.conventionalcommits.org/) PR title (`feat:`, `fix:`, `docs:` ...).

## Making a release

For maintainers. Say the last version is 0.16.0 and the new one 0.17.0:

1. Find the old version with `git grep -n "0\.16\.0"` and change it in `internal/version/version.go`, `README.md`, `docs/index.html` and `examples/`.
2. Add a part `## [0.17.0](…) (date)` at the top of [CHANGELOG.md](CHANGELOG.md). It becomes the text of the release page.
3. Commit, push to `main`, and wait until its checks pass.
4. Push the tag:

   ```bash
   git tag -a v0.17.0 -m "v0.17.0"
   git push origin v0.17.0
   ```

The tag starts two workflows: *Release* makes the release page with the binaries and `checksums.txt`, and *CI/CD* publishes the image as `0.17.0` and `latest`. *Release* stops when the changelog or `version.go` doesn't have the tag's version. Don't move a tag that is published: make a new version instead.

Read [AGENTS.md](AGENTS.md) for the architecture and the invariants every change must keep.
