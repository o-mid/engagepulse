# EngagePulse

EngagePulse is a multi-tenant Go backend for two demo brands. Partners POST signed player events (`deposit`, `bet_placed`, `session_heartbeat`). The service accepts each event once, publishes it through an outbox to Kafka, then updates VIP score, a welcome credit of 100, and a velocity flag. HTTP and gRPC reads are scoped to the caller's API key.

The credit path has no LLM. `make rulepatch` and `make shadow` are advisory CLIs and do not write balances.

## Quick start

Needs Go 1.22+, Docker Compose, `make`, `curl`, and `grep`.

```bash
cp .env.example .env
docker compose up -d postgres redpanda
make migrate
make run
```

`make run` loads `.env` when the file is present. The API listens on `127.0.0.1:8080`. In another terminal:

```bash
make demo
```

`make demo` signs traffic for `acme-casino` and `nova-sports`, waits until the outbox drains, then prints both player snapshots. A successful run shows Acme with `welcome_bonus`, VIP `silver` or `gold`, and `balance: 100`, and Nova with `welcome_bonus`, `integrity_flag: velocity`, and `balance: 100`.

If the Compose app image cannot download modules, keep using local `make run`. That is the path above.

## Architecture

```text
partner / loadgen / web BFF
        |
        v
POST /v1/events
  - JSON schema_version omitted or 1
  - X-Timestamp within 5 minutes
  - X-Signature = HMAC-SHA256(secret, timestamp + "." + raw body)
  - optional X-Key-Id during rotation overlap
  - insert outbox row, reply 202 + X-Trace-Id
        |
        v
outbox publisher --> Kafka player.events
        |
        v
worker, one Postgres transaction:
  lock player row
  mark event_id
  welcome --> VIP --> velocity
  credit ledger once per (tenant_id, event_id)
        |
        v
GET /v1/players/{id}   or   gRPC GetPlayer
  X-API-Key / x-api-key selects the tenant
```

Same `event_id` for one brand is accepted again as a retry and does not enqueue a second row. The worker skips a duplicate mark. The ledger unique key blocks a second welcome credit for that event.

Failed handler attempts retry up to 3 times, then land on `player.events.dlq`. Offset commit happens only after the DLQ write. Redrive is a new signed POST of the same `event_id`.

More detail: [docs/architecture.md](docs/architecture.md), [docs/concepts.md](docs/concepts.md).

## Known limits

- Two seeded demo tenants, not a tenant-provisioning API.
- Reward `balance` is demo points, not money.
- One process runs HTTP, gRPC, outbox publisher, and Kafka consumer.
- HMAC secrets and API keys are stored in Postgres as seeded demo values.
- DLQ redrive is a human signed ingest, not an automatic replay.
- `FAIL_INJECT` and `make soak` are local-only. Soak refuses Railway URLs.
- Hosted UI: [engagepulse-topaz.vercel.app](https://engagepulse-topaz.vercel.app). Hosted API is a separate deploy; local Compose still uses Redpanda.
- Tag `v0.3.0` recordings predate later reliability work on `develop`.

## Live console

Open Pulse Arena and click **Ignite live demo**. Ignite needs the Go API, Postgres, and Kafka. If the API is down, the console shows an offline banner and links the [Arena demo mp4](https://github.com/o-mid/engagepulse/releases/download/v0.3.0/engagepulse-web-arena-v0.3.0.mp4).

Local UI, with the API already running:

```bash
cd web && npm install && npm run dev
```

See [web/README.md](web/README.md).

## HTTP / gRPC

| What | Path |
| --- | --- |
| Send event | `POST /v1/events` (`X-Timestamp`, `X-Signature`, optional `X-Key-Id`; body max 1 MiB; ids max 128 bytes) |
| Rotate HMAC | `POST /v1/hmac/rotate` (`X-API-Key`; overlap for that brand only) |
| Read player | `GET /v1/players/{id}` (`X-API-Key`) |
| List dead letters | `GET /v1/dlq` (`X-API-Key`) |
| Tool call | `POST /v1/tools/{name}` (`X-API-Key`; `ingest` also timestamp + signature) |
| Read player (gRPC) | `GetPlayer` (metadata `x-api-key`) |
| Live | `GET /livez` (`/healthz` is the same) |
| Ready | `GET /readyz` (Postgres ping + Kafka dial) |
| Counters | `GET /metrics` |

Unknown brand, bad signature, missing timestamp, and stale timestamp all return 401. A player id that belongs to the other brand returns 404.

## Make targets

| Command | What it does |
| --- | --- |
| `make up` | Start Compose services |
| `make migrate` | Apply tables and seed brands |
| `make loadgen` | Send signed events |
| `make soak` | Local credit-once check with duplicate deliveries |
| `make demo` | Guided end-to-end run |
| `make replay` | Replay packs vs expected player JSON (`DATABASE_URL`) |
| `make replay-kafka` | Same packs through ingest, outbox, Kafka, consumer |
| `make rulepatch` | Advisory rule diff; does not write `internal/rules` |
| `make shadow` | Shadow vs velocity board; no credits |
| `make test` | `go test ./... -p 1` (set `DATABASE_URL` for DB tests) |

`make replay` is the contract for the two demo brands in `testdata/replay/`. `make replay-kafka` sends those packs through signed ingest and still credits once on a second run.

CI on `main` / `develop` runs `gofmt`, `go vet`, `golangci-lint`, `go test ./... -p 1`, `make replay`, and `make replay-kafka`.

## Docs

- [Simple concepts](docs/concepts.md)
- [How it is built](docs/architecture.md)
- [Allowlisted tools](docs/tools.md)
- [Web console](web/README.md)

## Demo recordings

Release `v0.3.0` web clips: [Arena](https://github.com/o-mid/engagepulse/releases/download/v0.3.0/engagepulse-web-arena-v0.3.0.mp4), [architecture](https://github.com/o-mid/engagepulse/releases/download/v0.3.0/engagepulse-web-architecture-v0.3.0.mp4), [tour](https://github.com/o-mid/engagepulse/releases/download/v0.3.0/engagepulse-web-tour-v0.3.0.mp4). CLI demo remains on `v0.2.1`.
