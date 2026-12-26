# ARCHITECTURE.md — Nexxnotify

## System Overview
```text
Callers (NexxAuth / Services)
  ──[Bearer JWT / API Key + IP Allowlist]──> Chi HTTP Server (internal/httpapi)
                                                  │
                ┌─────────────────────────────────┼─────────────────────────────────┐
                ▼                                 ▼                                 ▼
        Flow Resolver &                 Provider Registry &               NotifyConfig Store
        Interpolator                    Channel Adapters                  (secrets.Box sealed)
        (internal/flow)                 (SMS/Email/FCM/WhatsApp)          (internal/notifyconfig)
                └─────────────────────────────────┬─────────────────────────────────┘
                                                  ▼
                                  PostgreSQL (pgxpool + sqlc queries)
                                                  │
                              [Twilio DLR webhooks / background jobs]
                                                  ▼
                         NexxAuth Callback (POST /integrations/nexxnotify/delivery-status)
```

## Critical Subsystems & Invariants
1. **Startup & Production Guards (`cmd/api/main.go`, `internal/config/security.go`)**:
   - Loads env (`.env` optional), runs `cfg.CheckProduction()`, builds provider registry, runs embedded DB migrations + seed, seals/reseals stored provider credentials via `secrets.Box`, starts HTTP server and cancellable background jobs with `signal.NotifyContext`.
   - `httpapi.NewServer` refuses to run unauthenticated unless `DevMode` is explicitly enabled.
2. **Auth, Replay & Client IP (`internal/auth/`, `internal/httpapi/middleware.go`, `clientip.go`)**:
   - Supports public-key token verification (`auth.Verifier`) and API-key auth, tracks used token IDs in Postgres (`used_token_ids`), and respects `TrustedProxies` when evaluating `AllowedIPs`.
3. **Flows, Providers & Config Resolution (`internal/flow/`, `internal/provider/`, `internal/notifyconfig/`)**:
   - Flows define input contracts (`allows_content`, `allows_variables`, variable schemas) and per-channel configs (`sms`, `email`, `fcm`, `whatsapp`) without coupling to a specific provider.
   - Provider credentials are encrypted at rest (`secrets.Box`) and masked on all API/log outputs.
4. **Delivery Tracking & NexxAuth Callbacks (`internal/sends/`, `internal/httpapi/handlers_twilio.go`)**:
   - Twilio delivery reports are authenticated via `twilio_signature.go` and translated into the canonical vocabulary: `queued`, `sent`, `delivered`, `failed` (`invalid_recipient`, `blocked`, `expired`, `undeliverable`).
   - Final statuses (`delivered`, `failed`) never transition backwards; `sends.Notifier` pushes status updates to NexxAuth while `GET /sends/{id}` provides the pull safety net.
