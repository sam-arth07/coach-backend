# coach-backend

Go backend for the [Coach](../Coach) app. Implements every endpoint specified in
[`backend-implementation-guide.md`](../Coach/docs/backend-implementation-guide.md) — see
[CLAUDE.md](CLAUDE.md) for the architecture and design rationale.

Modular monolith, single Postgres DB, sized for ~1000 users. All hosting is free-tier.

## Stack

- **Go** + [chi](https://github.com/go-chi/chi) router
- **Postgres** via [sqlc](https://sqlc.dev) (typed SQL) + `pgx/v5`, migrations via
  [golang-migrate](https://github.com/golang-migrate/migrate)
- **Clerk** for auth (phone OTP, session JWTs) — this backend never touches SMS/OTP/JWT itself
- **S3-compatible object storage** (Cloudflare R2, AWS S3, ...) for photos, via presigned
  uploads; a local folder in development
- **Sentry** (error tracking) and **ConfigCat** (feature flags) — both optional, no-op if
  unconfigured

## Prerequisites

- [Go 1.26+](https://go.dev/dl/) (it downloads the exact version pinned in `go.mod` itself)
- [Docker Desktop](https://www.docker.com/products/docker-desktop/) (for local Postgres)
- `sqlc` and `migrate` CLIs:
  ```
  go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
  go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
  ```
  (or grab prebuilt binaries from their GitHub releases if `go install` is slow/unavailable)
- A [Clerk](https://clerk.com) application (free tier) — you need its **secret key**

## Offline / local setup

```
git clone <this-repo>
cd coach-backend
cp .env.example .env
```

Edit `.env`:
- `CLERK_SECRET_KEY` — required, from your Clerk dashboard → API Keys
- Everything else has a working local default (local Postgres, photos on disk) or is safely blank
  (Sentry/ConfigCat no-op when unset)

Bring up Postgres and apply migrations:

```
docker compose up -d postgres
migrate -path db/migrations -database "$DATABASE_URL" up
```

(`DATABASE_URL` in `.env` points at `localhost:5433` — deliberately not 5432, in case you have
another local Postgres already using the default port.)

Run the API:

```
go run ./cmd/api
```

Health check: `curl http://localhost:8080/healthz` → `{"status":"ok"}`

### Photos

With `S3_BUCKET` blank, a local API keeps photos in `data/media` and serves them itself. Nothing
else to run, and uploads work from the Android emulator and the iOS simulator.

If your `.env` is older than this and still has `S3_BUCKET=coach-media-dev`, blank that line.
Otherwise uploads go to LocalStack at `localhost:4566`, which has to be running and which the
Android emulator can't reach under that name.

To exercise the S3 code path, start LocalStack with
`docker compose --profile storage up -d localstack`, or use any S3-compatible bucket, and fill in
the `S3_*` values.

### Running tests

```
docker compose up -d postgres
TEST_DATABASE_URL="postgres://coach:coach@localhost:5433/coach?sslmode=disable" go test ./...
```

Database tests create a throwaway database per test on that server and drop it afterwards; your
dev data isn't touched. Without `TEST_DATABASE_URL` they are skipped and only the unit tests run.

## Hosted setup (preprod / prod)

Two environments, each with its own Neon DB branch and Render service, tracking different git
branches. Nothing here costs money at this scale.

### 1. Database — Neon

1. Create a free [Neon](https://neon.tech) project.
2. Create two branches: `prod` (or use the default `main` branch) and `preprod` — Neon
   branching gives each its own isolated Postgres for free.
3. Grab each branch's connection string — that's your `DATABASE_URL` per environment.
4. Apply migrations to each: `migrate -path db/migrations -database "<neon-connection-string>" up`

### 2. Object storage — Cloudflare R2 (or AWS S3)

1. Create an R2 bucket (free tier: 10GB storage, no egress fee).
2. Create an API token with R2 read/write access → gives you `S3_ACCESS_KEY_ID` /
   `S3_SECRET_ACCESS_KEY`.
3. `S3_ENDPOINT` is your R2 account's S3-compatible endpoint
   (`https://<account-id>.r2.cloudflarestorage.com`), `S3_REGION=auto`,
   `S3_FORCE_PATH_STYLE=false`.
4. Give the bucket a public address (custom domain or CDN) and set `S3_PUBLIC_BASE_URL` to it, so
   the app loads photos from there. Without it every photo goes through this API first. The
   database stores only photo keys, so this can change at any time.

Until a bucket is set, the hosted API runs normally but answers photo uploads with
503 `PHOTO_STORAGE_UNAVAILABLE`, which also stops new users at the app's selfie step.

### 3. Compute — Render

1. Push this repo to GitHub.
2. In Render, "New +" → "Blueprint" → point at this repo. `render.yaml` at the repo root
   defines two free web services: `coach-api-prod` (tracks `main`) and `coach-api-preprod`
   (tracks a `preprod` branch you create off `main`).
3. For **each** service, fill in the env vars marked `sync: false` in `render.yaml` via the
   Render dashboard (never commit real secrets): `DATABASE_URL` (that environment's Neon
   branch), `CLERK_SECRET_KEY`, the `S3_*` vars, `ADMIN_API_KEY` (any long random string — see
   below), and optionally `SENTRY_DSN` / `CONFIGCAT_SDK_KEY`.
4. Push to the tracked branch → Render builds the `Dockerfile` and deploys automatically.

Render's free tier spins down after 15 min idle (cold start ~30s on the next request) — fine
for preprod/testing. When real traffic shows up, bump `coach-api-prod` to a paid instance in
the Render dashboard; no code change needed.

### Admin actions

Coach verification (guide §9 — manual/admin-set, no self-serve flow) is gated by a shared
secret, not a full admin-user system (deliberately minimal for v1). Set `ADMIN_API_KEY` to any
long random value, then:

```
curl -X PATCH https://<host>/admin/coaches/<coachId>/verification \
  -H "X-Admin-Key: $ADMIN_API_KEY" -H "Content-Type: application/json" \
  -d '{"status":"VERIFIED"}'
```

## Seeding sample data

```
go run ./cmd/seed
```

Inserts the same 7 categories / 10 coaches / 2 coachees / 3 threads the client's mock
repositories used to ship with (`MockCoachRepository.kt`, `MockQueriesRepository.kt`), so the
app has something realistic to browse against a real backend. Idempotent — checks for one
known seed row first and no-ops if already seeded. Local/preprod only, never run against prod.
Seeded identities are fake (`clerk_user_id` like `seed_clerk_c1`, no real Clerk account behind
them) — you can't sign in as them through the app, they're for browsing/read-path testing only.

## Merge checks

Every pull request runs `.github/workflows/ci.yml` and `codeql.yml`. **All checks passed** is
green only when every job in `ci.yml` is, so it's the one to mark as required.

| Check | Fails when | Run it locally |
|---|---|---|
| Lint | formatting or a rule in `.golangci.yml` is broken | `make lint` (`make fmt` fixes formatting) |
| Repository hygiene | a file is over 500 KB, a secret is committed, or a workflow is invalid | `make check-files secrets lint-workflows` |
| Generated code | `go.mod`/`go.sum` or the sqlc output is stale | `make check-generated` |
| Migrations | a file is unpaired, misnumbered or edited after merging, or `down` doesn't undo `up` | `make check-migrations`; `make check-migrations-roundtrip` with `DATABASE_URL` set to an **empty** database |
| Vulnerabilities | our code calls something with a known vulnerability | `make vuln` |
| Docker image | the image doesn't build, or doesn't start and reach Postgres | `docker build .` |
| build-test | vet, build or a test fails | `make vet build test` |

Tool versions are pinned in the `Makefile`. Dependabot proposes dependency and action updates
once a month.

## API surface

Full endpoint-by-endpoint mapping lives in
[`backend-implementation-guide.md`](../Coach/docs/backend-implementation-guide.md) §5 — every
route in this backend traces back to a row in that document's tables.

## Environments summary

| Env | Branch | DB | Purpose |
|---|---|---|---|
| local | any | docker-compose Postgres | day-to-day dev, fully offline-capable |
| preprod | `preprod` | Neon `preprod` branch | testing against a hosted, shareable instance |
| prod | `main` | Neon `prod`/`main` branch | real users |
