# CSM Activity Stream Service

Go HTTP server (`net/http`, Go 1.26+) serving the case-activity SSE endpoint (`GET /cases/{id}/activities/stream`) on a dedicated listener (default `:9092`). Consumes the `case-events` Azure Event Hub topic in its own per-replica consumer group (`LatestOffset`) and fans case update events (comment added, status changed, assigned, severity changed, acknowledged) to connected SSE clients via an in-process `BroadcastHub`.

Extracted from `apps/csm-portal/backend` (internal/stream, internal/caseevents, internal/eventbus consumer, and the :9092 listener in cmd/server/main.go). That backend no longer serves the SSE stream, nor does it publish to the topic anymore — its own `internal/eventbus`/`internal/eventpublisher`/`internal/events` were removed entirely; `entity-service` is now the sole publisher of `case-events`.

## Why a separate service

- The REST API's :8080 listener has `WriteTimeout`/`IdleTimeout` that would kill long-lived SSE connections. The stream needs its own listener with both timeouts disabled.
- Horizontal scale: each replica must see 100% of events (per-replica consumer group + `LatestOffset`), and the BroadcastHub only knows its own process's subscribers. Separating the stream lets it scale independently of the BFF.
- Choreo deployment: the stream has its own endpoint declaration (`.choreo/component.yaml`) and OpenAPI spec (`openapi-stream.yaml`), distinct from the main `csm-portal-backend` REST API.

## Event flow

```
entity-service ──▶ Event Hub "case-events" ──▶ this service (consumer group per replica) ──▶ BroadcastHub ──▶ browser EventSource
```

Only `case.comment_added`, `case.status_changed`, `case.assigned`, `case.severity_changed` and `case.acknowledged` are broadcast. The payload is minimal: `{caseId, type, timestamp}` — no comment text, field values, names or emails.

## Auth

The SSE endpoint validates `x-jwt-assertion` (and optional `x-user-id-token`) on every request via the same `middleware.Auth` chain as `csm-portal-backend`. There is no separate ticket/token-exchange step. The browser connects with these headers directly via an EventSource polyfill (`@sanity/eventsource`) — native `EventSource` cannot set custom headers.

The incoming `x-user-id-token` is forwarded to the entity-service `GetCase` call (upstream ACL check) so a caller can only subscribe to a case they're authorized to read.

The exception is `CASE_STREAM_READ_ROLES`: a caller whose validated `x-jwt-assertion` `roles` claim (string or array; exact match; `groups` ignored) holds a listed role is subscribed with no `GetCase` call, on both SSE routes. Those roles are trusted only because the assertion's signature is verified, so keep `AUTH_TOKEN_VALIDATOR_ENABLED` on wherever this is set.

## Middleware chain

`SecurityHeaders → CORS → CorrelationID → Auth → Logger → Mux`

- `SecurityHeaders`: `X-Content-Type-Options: nosniff`, `Content-Security-Policy: upgrade-insecure-requests`, `Strict-Transport-Security: max-age=31536000; includeSubDomains`
- `CORS`: fail-closed (comma-separated `STREAM_CORS_ALLOWED_ORIGINS`; unset denies all). Must wrap Auth (preflight carries no x-jwt-assertion). In Choreo prod the gateway supplies CORS itself; this matters for local dev.
- `CorrelationID`: reads `X-CSM-Correlation-ID` or generates UUID v4; stores in context (for slog + entity client); echoes in response.
- `Auth`: validates `x-jwt-assertion` JWT (JWKS/Issuer/Audiences/ClockSkew). Stores `UserInfo` in context; also extracts `x-user-id-token` (falls back to `x-jwt-assertion`) and puts it in the entity client context via `entity.WithUserIDToken`.
- `Logger`: logs method/path/status/elapsed via slog; correlation ID + userID auto-injected via context.

`ConfigureLogger()` must be called at startup.

## Config (environment variables)

| Variable | Required | Description |
|---|---|---|
| `EVENT_HUB_BROKER` | No — optional feature gate | Kafka-compatible bootstrap address, e.g. `<namespace>.servicebus.windows.net:9093`. Left unset, the service starts and serves only the health check; the SSE endpoints return 503 |
| `EVENT_HUB_CONNECTION_STRING` | Required once `EVENT_HUB_BROKER` is set | Shared Access Policy connection string (namespace-scoped, no EntityPath) |
| `EVENT_HUB_TOPIC` | Required once `EVENT_HUB_BROKER` is set | Event Hub name = Kafka topic (`case-events`) |
| `EVENT_HUB_CONSUMER_GROUP` | No (default `csm-portal-activity-stream-service`) | Base consumer group name (suffixed per-replica with `-replica-<hostname>`) |
| `STREAM_PORT` | No (default 9092) | Port the SSE listener binds to |
| `STREAM_CORS_ALLOWED_ORIGINS` | No | Comma-separated browser Origins for the SSE endpoint; fail-closed |
| `CASE_STREAM_READ_ROLES` | No | Comma-separated token role names that may read any case (skips the entity-service check). Unset: every stream is checked |
| `AUTH_JWKS_ENDPOINT` | Yes | JWKS URL for JWT validation |
| `AUTH_ISSUER` | Yes | Expected `iss` claim |
| `AUTH_AUDIENCE` | Yes | Comma-separated accepted `aud` values |
| `AUTH_TOKEN_VALIDATOR_ENABLED` | No (default true) | Set `false` to decode without signature (local dev) |
| `OAUTH2_CLIENT_ID` | Yes | Client ID for entity-service calls (client-credentials) |
| `OAUTH2_CLIENT_SECRET` | Yes | Client secret for entity-service calls |
| `OAUTH2_TOKEN_URL` | Yes | Token endpoint URL |
| `CUSTOMER_ENTITY_BASE_URL` | Yes | Base URL of the entity service (e.g. `https://entity-service/...`) |
| `CUSTOMER_ENTITY_SCOPES` | No | Comma-separated scopes for entity-service |

## Running locally

```bash
# from integrations/csm-portal-activity-stream-service
go run ./cmd/server/main.go
```

The server auto-loads `.env` from the working directory at startup.

## Testing

```bash
go test -race ./...
```

## Deployment (Choreo)

See `.choreo/component.yaml` (one endpoint: :9092 with `openapi-stream.yaml`, serving the SSE routes and `GET /health`, which is the liveness probe and skips auth). Public network visibility.

## Packages

- `internal/apierror` — typed upstream error (mirrors csm-portal-backend/internal/apierror)
- `internal/events` — `Envelope` + event types (hand-synced copy; keep in sync with csm-notification-service's and entity-service's own copies)
- `internal/eventbus` — `Consumer` (simple: no retry/DLQ; commit after Handle; `LatestOffset`; per-replica group suffix)
- `internal/stream` — `BroadcastHub` (in-process pub-sub per case ID; `subscriberBuffer=4`; non-blocking publish)
- `internal/caseevents` — `Handler` (consumes events, fans to BroadcastHub for the two SSE types)
- `internal/entity` — minimal `CustomerEntityClient` (only `GetCase`, OAuth2 client-credentials, forwards `x-user-id-token` + correlation ID)
- `internal/middleware` — `Auth`, `CORS`, `CorrelationID`, `Logger`, `SecurityHeaders` (mirrors csm-portal-backend)
- `internal/handler` — `StreamCaseActivities` SSE handler + `response.go` helpers (`writeError`, `mapUpstreamErrorGeneric`, error constants)

## Known limitations

- No per-user/per-replica cap on concurrent SSE connections (same as csm-portal-backend's `StreamCaseActivities` doc comment). A hostile client could exhaust goroutines/FDs.
- `Envelope` is hand-synced across three Go modules — changes must be propagated manually to csm-notification-service's and entity-service's own `internal/events`.
- A redeploy (new pod/hostname) causes one-time replay of retained events (accepted tradeoff).
- Consumer groups accumulate forever on the broker (no API to delete).

## Adding a new event type to SSE

1. Add the type to `internal/events/events.go` (mirror csm-notification-service).
2. Add it to the switch in `internal/caseevents/handler.go` (broadcast to hub).
3. Update `openapi-stream.yaml` if the payload shape changes.
4. Frontend hooks (`useCaseActivityStream` in webapp + microapp) already invalidate on any `case_updated` event — no frontend change needed unless the event type needs different handling.

## Security

- Never commit secrets — API keys, tokens, passwords, service URLs with credentials must not appear in source or config.
- No sensitive data in logs — do not log request bodies, JWT payloads, or user PII; log only IDs and error summaries.
- JWT is the only auth mechanism — all endpoints validate the caller via `middleware.UserInfoFromContext`; no public endpoints.
- Error messages — never leak upstream error details or stack traces to the caller; use the fixed error constants or a short fallback message (see `mapUpstreamErrorGeneric`).
- Run `go vet` + `go test -race` before opening a PR.