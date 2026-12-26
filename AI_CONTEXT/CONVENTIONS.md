# CONVENTIONS.md — Nexxnotify
<!-- Detail behind AGENTS.md §1. Rules stated there (fail-closed auth, sealed credentials, provider-agnostic
     flows, sqlc/migration discipline, delivery-status contract) are not repeated here. -->

## Go
- **Domain types**: Reuse structs in `internal/<domain>/`; use struct embedding only when promoted fields/methods are intended. Avoid `any` when a concrete type or generic works, and avoid mutable package-level state.
- **Interfaces**: Keep them small and define them at the consumer side, only when a second implementation or test seam is needed.
- **Errors**: Never discard errors with `_` unless a comment explains why. Wrap with context via `fmt.Errorf("doing x: %w", err)` and inspect with `errors.Is`/`errors.As`. Never `panic` for expected failures.
- **Context & concurrency**: Pass `context.Context` first for all I/O and cancellable work; never store it in structs. Every goroutine needs a shutdown path tied to context cancellation.
- **HTTP boundaries**: Decode JSON into dedicated request structs and validate in the handler (`internal/httpapi/`); never expose `internal/db` sqlc models in responses.
- **Migrations**: Add `.up.sql`/`.down.sql` pairs.
- **Logging**: Use structured `log/slog`; never log credentials, encryption keys, auth headers, or unmasked secrets.

## Tests
- Prefer table-driven tests (`t.Run`) when several cases share logic.
- Keep unit tests fast and deterministic, with no live provider calls; DB integration tests go through `internal/httpapi/testenv_test.go` (`NEXXNOTIFY_REQUIRE_DB=true` makes a missing DB fail instead of skip).
- A bug fix gets a regression test that fails without the fix. Run the package first, then `go test -race ./...`.

## Deploy
- Never set `NEXXNOTIFY_DEV_MODE=true` in deploy configs or bake `.env` secrets/keys into images; keep env vars aligned with `.env.example`.
- `deploy.sh` checks the security settings before starting; keep migrations and graceful shutdown (`SIGTERM`) working, and images minimal and non-root.
