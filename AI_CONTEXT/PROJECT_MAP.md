# PROJECT_MAP.md — Nexxnotify

## Directory Index
| Path | Responsibility | Key Files |
|---|---|---|
| `cmd/api/` | Binary entrypoint, provider registry wiring, DB migration/seeding, background jobs | `main.go`, `registry.go`, `seed.go`, `jobs.go`, `mask.go` |
| `internal/httpapi/` | Chi router, auth/IP middleware, REST handlers, Twilio webhooks, integration tests | `server.go`, `middleware.go`, `clientip.go`, `handlers_send.go`, `dispatch.go`, `flows.go`, `flow_channels.go`, `admin_config.go`, `admin_test_send.go`, `handlers_providers.go`, `handlers_twilio.go`, `pricing.go`, `countries.go`, `carriers.go` |
| `internal/auth/` | Request token verifier & single-use token-ID replay guard | `verifier.go`, `token_ids.go` |
| `internal/config/` | Env configuration, production safety checks, provider & security config | `config.go`, `security.go`, `providers.go` |
| `internal/flow/` | Flow domain model, channel/config resolution, `{{var}}` template interpolation | `flow.go`, `resolver.go`, `interpolate.go` |
| `internal/provider/` | Provider registry, dispatch orchestration, SMS/Email/FCM/WhatsApp adapters & signatures | `provider.go`, `registry.go`, `dispatch.go`, `sender*.go`, `twilio.go`, `twilio_signature.go`, `resend.go`, `ses.go`, `smtp.go`, `fcm.go`, `infobip.go`, `rejection.go`, `jwt.go`, `pem.go` |
| `internal/notifyconfig/` | Platform/tenant channel config profiles, credential sealing & masking | `catalog.go`, `model.go`, `profiles.go`, `store.go`, `seal.go`, `mask.go` |
| `internal/secrets/` | Authenticated encryption box for stored provider credentials | `box.go` |
| `internal/sends/` | Send tracking store, Twilio status mapping, async NexxAuth delivery callbacks | `model.go`, `store.go`, `callbacks.go`, `twilio.go` |
| `internal/db/` | Migration runner (`migrate.go`), SQL migrations (`migrations/`), SQL queries (`queries/`), sqlc-generated code (`*.sql.go`, `models.go`, `db.go`) | `migrate.go`, `migrations/000001..000005`, `queries/*.sql` |
| `docs/` | Flows & sending API guide | `docs/flows-and-sending.md` |
| Deploy / Tooling | Docker, compose, Makefile, sqlc config | `Dockerfile`, `docker-compose.yml`, `deploy.sh`, `Makefile`, `sqlc.yaml` |

## Hot Paths
- **Startup & jobs**: `cmd/api/main.go`, `cmd/api/jobs.go`
- **HTTP & auth boundary**: `internal/httpapi/server.go`, `internal/httpapi/middleware.go`, `internal/auth/verifier.go`
- **Send pipeline**: `internal/httpapi/handlers_send.go` → `internal/httpapi/dispatch.go` → `internal/flow/resolver.go` → `internal/provider/dispatch.go` → `internal/sends/store.go`
- **Sibling consumer**: `../nexxauth/` (see `../nexxauth/docs/NEXXNOTIFY_DELIVERY_STATUS.md`)

## Do-Not-Read / Heavy Paths
- `Plan.md` (65 KB) — design plan; grep headings only, never read in full.
- `bin/`, `go.sum`, `.env` — build artifacts, lockfile, secrets.
- `internal/db/*.sql.go`, `internal/db/models.go`, `internal/db/db.go` — sqlc generated; never hand-edit (grep symbols as needed).
