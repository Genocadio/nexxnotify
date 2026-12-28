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
   - **Trust model**: every authenticated caller is fully trusted. NexxAuth is the only intended caller (its `NexxnotifyTokenSigner` mints the tokens), and tenant isolation is NexxAuth's job, so handlers such as `GET /sends/{id}` do not scope by tenant. Before giving any other or less-trusted caller credentials, add a tenant claim to tokens and scope reads by it.
3. **Channel switches need a provider (`internal/httpapi/admin_config.go`)**: Every channel defaults to off. `PUT /admin/channels/{ch}` refuses to turn one on (409) until an enabled profile in reach (the tenant's own, else global) or an environment provider can send it, and adding a provider never turns a channel on. `GET /admin/config` reports `enabled` as switch-and-provider, plus `has_provider`; saving or deleting a profile switches off channels left without one, and sends on such a channel are skipped.
4. **Flows, Providers & Config Resolution (`internal/flow/`, `internal/provider/`, `internal/notifyconfig/`)**:
   - Flows define input contracts (`allows_content`, `allows_variables`, variable schemas) and per-channel configs (`sms`, `email`, `fcm`, `whatsapp`) without coupling to a specific provider.
   - Provider credentials are encrypted at rest (`secrets.Box`) and masked on all API/log outputs.
5. **Delivery Tracking & NexxAuth Callbacks (`internal/sends/`, `internal/httpapi/handlers_twilio.go`)**:
   - Twilio delivery reports are authenticated via `twilio_signature.go` and translated into the canonical vocabulary: `queued`, `sent`, `delivered`, `failed` (`invalid_recipient`, `blocked`, `expired`, `undeliverable`).
   - Final statuses (`delivered`, `failed`) never transition backwards; `sends.Notifier` pushes status updates to NexxAuth while `GET /sends/{id}` provides the pull safety net.
   - A callback that keeps failing is dropped after its last retry and logged at Error as `status callback dropped after retries` (`internal/sends/callbacks.go`). Alert on that line: from then on, only NexxAuth's polling can resolve that send.
