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
- **S3-compatible object storage** (Neon, Cloudflare R2, ...) for photos, via presigned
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
```

The API applies pending migrations itself when it starts.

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

## Hosted setup

One hosted environment for now, `coach-backend` on Render, deployed from `master` and
served at https://coach-backend-trin.onrender.com.
Prod is the same setup again when there are real users: its own Neon project and Clerk
production keys, and a second service in `render.yaml`. Nothing here costs money at this scale.

### 1. Database (Neon)

Create a free [Neon](https://neon.com) project in Singapore, next to the API. Its connection string
is `DATABASE_URL`.

There is no migration step. The API applies pending migrations before it starts serving, so a
deploy whose migration fails never goes live and Render keeps the previous version running.
`schema_migrations` is then marked dirty: the previous version can still restart, but builds with that
migration refuse to start until someone looks. Check what the migration left behind, then run `migrate ... force <last good version>` and deploy the fix.
Rolling back to an older build is fine; it leaves a newer database alone. That only works if a
migration keeps the previous version running, so drop or rename a column one deploy after the code
stops using it.

### 2. Photos (Neon Object Storage)

Neon has S3-compatible storage in the same project, free up to 5 GB and without a payment card.

1. Create a private bucket with the name in `render.yaml`, on the project's main branch.
2. Create a credential with `storage:read` and `storage:write`. It gives you `S3_ENDPOINT`,
   `S3_ACCESS_KEY_ID` and `S3_SECRET_ACCESS_KEY` (Neon shows them with an `AWS_` prefix).

Photo downloads and database traffic share the free plan's 5 GB of transfer a month. Past it Neon
suspends the project until the next month rather than charging. If that gets close, any other
S3-compatible service works: change the `S3_*` values and copy the files over, since the database
stores only photo keys. With a public address or CDN in front of the bucket, set
`S3_PUBLIC_BASE_URL` so photos stop going through this API first.

With `S3_BUCKET` blank, the hosted API runs normally but answers photo uploads with
503 `PHOTO_STORAGE_UNAVAILABLE`, which also stops new users at the app's selfie step.

### 3. API (Render)

The current service was created by hand with the settings in `render.yaml`; its secrets are under the
service's **Environment**. To build another one, use **New > Blueprint**, connect this repo and choose
`master`. It reads `render.yaml` and asks for the secrets marked `sync: false`, but only when the
service is first created. Never commit them.

The free instance sleeps after 15 minutes idle, and the next request then takes about a minute.
When real traffic shows up, pick a paid instance in the service's settings on Render, and make the same
change in `render.yaml`, which the running service doesn't follow.

### 4. Push notifications (Firebase)

Without a key the API runs normally and sends no notifications.

1. In the [Firebase console](https://console.firebase.google.com), open the project the app uses, then
   **Project settings > Service accounts > Generate new private key**.
2. Paste the whole contents of the file into `FCM_SERVICE_ACCOUNT_JSON` under the service's
   **Environment** on Render, then delete the file. Never commit it.

The free plan of Firebase is enough and doesn't ask for a card. While the free Render instance sleeps,
retries wait until the next request wakes it. How it works: [`push/README.md`](push/README.md).

### Admin actions

Coach verification (guide §9 — manual/admin-set, no self-serve flow) is gated by a shared
secret, not a full admin-user system (deliberately minimal for v1). `ADMIN_API_KEY` is any long
random value, set under the service's **Environment**.

```
curl -X PATCH https://<host>/admin/coaches/<coachId>/verification \
  -H "X-Admin-Key: $ADMIN_API_KEY" -H "Content-Type: application/json" \
  -d '{"status":"VERIFIED"}'
```

## Seeding sample data

```
go run ./cmd/seed
```

Inserts the same 10 coaches / 2 coachees / 3 threads the client's mock
repositories used to ship with (`MockCoachRepository.kt`, `MockQueriesRepository.kt`), so the
app has something realistic to browse against a real backend. Idempotent — checks for one
known seed row first and no-ops if already seeded. The 7 categories come from the migrations. Local/preprod only, never run against prod.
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
| preprod | `master` | Neon | testing against a hosted, shareable instance |
| prod | not set up yet | its own Neon project | real users |
