# AGENTS.md — Nexxnotify Operating Contract

Multi-channel notification delivery service for **Nexxserve**, built in Go 1.26 (`chi/v5` + `pgx/v5` + `sqlc` + `golang-migrate` + PostgreSQL).

## 1. Non-Negotiable Security & Code Invariants
1. **Fail-Closed Auth**: Outside explicit `NEXXNOTIFY_DEV_MODE`, server must refuse to start without authentication (`APIKey` or `PublicKey` verifier). Preserve token-ID replay prevention (`used_token_ids`), IP allowlists, trusted-proxy handling (`clientip.go`), and Twilio webhook signature checks (`twilio_signature.go`).
2. **Sealed Provider Credentials**: Provider credentials stored in DB profiles must remain encrypted via `internal/secrets/box.go` (`notifyconfig.Store.Reseal` on startup) and masked in API responses/logs (`notifyconfig/mask.go`, `cmd/api/mask.go`). Never log secrets, API keys, or provider auth tokens.
3. **Channel-Agnostic Flow Engine**: Core flow resolution/interpolation (`internal/flow/`) stays provider-agnostic; add providers via `internal/provider/` adapters.
4. **sqlc & Migrations Discipline**: Never hand-edit sqlc-generated files (`internal/db/*.sql.go`, `internal/db/models.go`, `internal/db/db.go`). Edit `internal/db/queries/*.sql` or append new `internal/db/migrations/*.sql` pairs and run `make sqlc`.
5. **NexxAuth Delivery-Status Contract**: Callback payloads and `GET /sends/{id}` status vocabulary (`queued|sent|delivered|failed` + `invalid_recipient|blocked|expired|undeliverable`) must stay synchronized with `../nexxauth/docs/NEXXNOTIFY_DELIVERY_STATUS.md`. Never mutate a final status (`delivered`/`failed`).

## 2. Fast Verification (Run Narrowest Scope First)
- **Single test**: `go test ./internal/<pkg> -run TestName`
- **Format & static checks**: `gofmt -l -w . && go vet ./... && golangci-lint run`
- **Full race test suite**: `go test -race ./...`
- **Regenerate sqlc**: `make sqlc`

## 3. Progressive Context Index (Read ONLY When Relevant)
- **Package map (`cmd/api`, `internal/*`, migrations, queries)** → `AI_CONTEXT/PROJECT_MAP.md`
- **Request pipeline, sealed secrets, flow/provider dispatch, NexxAuth callbacks** → `AI_CONTEXT/ARCHITECTURE.md`
- **Go idioms, error wrapping, concurrency & sqlc conventions** → `AI_CONTEXT/CONVENTIONS.md`
- **Resuming or handing off active work** → `AI_CONTEXT/CURRENT_WORK.md`
- **Heavy reference docs (grep specific headings—do NOT read in full)**: `Plan.md` (65 KB, 1,281 lines), `docs/flows-and-sending.md` (583 lines).

## 4. Token & Workflow Discipline
- Never read `bin/`, `go.sum`, real `.env` files (`.env.example` is fine), or all of `Plan.md`; grep `internal/db/*.sql.go` by symbol instead of reading every generated file.
- **This applies to shell commands too** (`cat`, `head`, `less`, `grep -r` without excludes): tool deny-lists only cover file-read tools.
- Each rule has one home: this file (invariants, commands) or `AI_CONTEXT/` (detail). Tool-specific files (`.claude/rules/`, skills) only point here—edit rules here, not there.
- Use `code-explorer` for multi-package tracing and `test-specialist` for verbose `go test -race` / integration logs when available.
- **Push config & commit message (`push` script)**: Maintain untracked `.push.yml` (create via `push --init` if missing; update `branch:` whenever switching or requesting a new branch—`push` creates it if absent—and add scratch dirs to `exclude:`). After code changes, maintain untracked `AI_CONTEXT/COMMIT_MSG.md` (overwrite if missing or starting with `<!-- COMMITTED:`; update/append new changes if still uncommitted). When asked to commit or push, always use `push` (`push -c` for commit-only, `push` for commit+push)—never raw `git commit`/`git push`.
- Before ending a session or switching tools, update `AI_CONTEXT/CURRENT_WORK.md` (<= 40 lines, local only—git-ignored).
