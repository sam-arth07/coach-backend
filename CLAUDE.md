# coach-backend

Backend for the "Coach" KMP/Compose app (`C:\Users\Samarth\Desktop\Coach`). The spec this
whole repo implements is `C:\Users\Samarth\Desktop\Coach\docs\backend-implementation-guide.md`
— every endpoint, field name, and nullability rule in this codebase traces back to that
document. Read it first if something here seems arbitrary; it usually isn't.

Sized for ~1000 users. Go modular monolith, single Postgres DB, all hosting free-tier.

## Status (update this section as PRs land)

| PR | Scope | Status |
|----|-------|--------|
| PR0 | Scaffold: config, logger, chi router, apierror, Dockerfile, docker-compose, CI | done |
| PR1 | Schema migrations (all tables) + sqlc scaffolding | done |
| PR2 | Clerk auth middleware, user/role sync (`GET /me`, `POST /me/role`) | done |
| PR3 | Coach discovery + coach's own profile + ranking scorer | done |
| PR4 | Coachee profile | done |
| PR5 | Media (presigned upload to S3, or to disk in local dev) | done |
| PR6 | Interests/leads | done |
| PR7 | Reviews | done |
| PR8 | Messaging (threads/messages) | done |
| PR9 | Admin verification + responsiveness batch job | done |
| PR10 | render.yaml, README, `cmd/api/main.go` wiring, `cmd/seed` all done; live-DB verified | done |

All domain packages built in parallel worktrees (`pr3-coach` .. `pr9-admin-jobs`), reviewed,
and merged into `master` one at a time — each merge hit the same one conflict shape
(`internal/platform/db/sqlcgen/querier.go`, resolved by `sqlc generate` after merge, never by
hand-editing generated code) plus one real issue: two domains independently named a query
`CoachProfileExists` (sqlc's query names are global, not per-file) — renamed messaging's to
`CoachProfileExistsForThread`. `go build ./... && go vet ./... && go test ./...` all green on
`master` as of the last commit in this file's history.

**Core flow (after PR10)**: `PUT /me/coach-profile` stores `deliveryMode`/`subcategory`/`location`,
which is what makes a coach listable. Rules that aren't obvious from a single package:
- `POST /interests` also writes the message to the coach's inbox, in the same transaction.
  `internal/interest` declares an `Inbox` interface that `internal/messaging` implements; that
  (interface plus the caller's `pgx.Tx`) is the pattern for any write spanning two domains.
- `availabilitySet` false means paused: the coach leaves every list and search, and starting a
  conversation returns 409 `COACH_NOT_ACCEPTING`. Existing conversations carry on, and
  `GET /coaches/{id}` still works, with `acceptingRequests` false. The check is in messaging's
  `addCoacheeMessage`, so any new way to start a conversation gets it too.
- `POST /threads` on an existing pair **appends** the message (200). It used to drop it.
- `GET /me/threads?q=` finds conversations by the other person's name, and `GET /threads/{id}` gets one without marking it as
  read. The app needs both because its inbox only holds the newest 100.
- An open chat polls `GET /threads/{id}/messages?after=<id>`, with the last id a *GET* returned. The id
  from the client's own POST would step over a reply that crossed with it. It is only safe because
  messages in a thread commit in `messages.seq` order, so every write goes through messaging's
  `appendMessage`, which locks the thread row first. Order by `seq`, never by `sent_at`.
- `POST /interests` and `POST /threads/{id}/messages` take an optional `requestId` (a UUID the app
  makes up). Repeating it returns what the first attempt stored, with 200 instead of 201, so a retry
  after a lost response never sends twice. New text needs a new id.
- Bookings (`internal/booking`): the coach sets weekly hours in their own time zone, `GET /coaches/{id}/slots`
  lists the free times of the next 14 days, `POST /bookings` books one right away. The coach
  doesn't have to accept it (Samarth's choice), and either side can cancel before it starts.
  Only the learner can move one (`POST /bookings/{id}/move`), since the coach doesn't know when they are free.
  It keeps the length it was booked with, so its times come from `GET /bookings/{id}/slots`, not from the coach's slots.
  `daysOff` in the hours are single dates without sessions; ones already booked that day stay. Leaving it out of the
  `PUT` keeps them, because older apps don't send it. `PUT /me/days-off/{day}` adds one and cancels that day's sessions with a reason, for a coach who is ill. A coach closes a single time with `PUT /me/session-times/{startsAtEpochMs}`;
  a closed time is stored with its end, and closes every slot it overlaps when the session length changes. The `bookings_no_overlap` constraint is what prevents double booking. `upcoming` is worked out in the
  `booking_details` view, so read bookings through it. A booking posts a chat message from each side; the
  coach's "Session confirmed" is what keeps it from lowering their reply rate. A cancellation posts one too. Each locks the
  conversation, then the coach's `booking_settings` row, then the booking. A coach with booking hours has
  their profile's `sessionDays` taken from those; what `PUT /me/coach-profile` sends is ignored. No payment goes through the app.
  `meetingLink` in the hours is the one place where all the coach's online sessions are; leaving it out of the `PUT` keeps it too. Only
  the two people of an upcoming online session see it, on the booking, so don't put it on anything public.
  `address` is the same for sessions in person, and often a home: the public profile only has the area.
  `laterStartsAtEpochMs` books the same time in later weeks along with it, all or none, from `GET /coaches/{id}/later-slots`. That is the only way to
  get further ahead than 14 days. They are separate bookings afterwards, but one chat message announces them.
  So the coach's own `/me/session-times` cover those weeks too, and a session that is weeks ahead can move to a day near it.
  The coach can note that a session was paid (`PUT /bookings/{id}/paid`), and both sides see it. `GET /me/earnings` adds up their
  sessions that took place, and `GET /me/bookings?as=coach&when=unpaid` lists the ones still to be paid. It is only a note: no payment is checked.
  Sessions a learner paid for in advance (`prepaid.go`): the coach notes how many are left (`PUT /me/learners/{threadId}/prepaid-sessions`, which also posts
  a chat message), a booking uses one up and is `paid` and `prepaid` right away, and a cancellation gives it back. The number only changes while the conversation is locked.
  The learner sees what they have left with each coach at `GET /me/prepaid-sessions`.
  `GET /coaches/next-free` has the first free time of every listed coach, for the lists; it works them out for all at once. With `?timeZone=` it also has the parts of the week with free times (`freeAt`), for a filter.
  The learner can change the `note` they booked with until the session starts (`PUT /bookings/{id}/note`); the coach is notified, without a chat message.
  After a session has started, the coach can write a summary for the learner (`PUT /bookings/{id}/summary`), which both see on the
  booking. The learner is notified of the first version only. `GET /bookings/{id}/earlier-summaries` has those of
  the pair's sessions before this one, so both can look up what was agreed last time. It is not the private note about a learner, which is in `internal/learner`.
  `GET /me/progress?as=&timeZone=` adds up what someone achieved on either side: sessions that took place, their time, people and weeks in a row.
- Someone who takes on their second role keeps the name and photo of their first: `POST /me/role` starts the other profile
  with them (`auth.ProfileStarter`), so the app doesn't ask again. After that the two profiles are separate.
- `DELETE /me` (`internal/account`) deletes an account. The `users` row stays with `deleted_at` set and nothing
  personal in it, so the other person keeps the conversation, past sessions and ratings, shown as "Deleted account".
  Upcoming sessions are cancelled with a chat message. So `ON DELETE CASCADE` on users never fires: a package that
  stores anything about a person needs an `EraseUser` and a place in the list in `cmd/api/main.go`. Clerk and the
  photos are deleted right after the transaction and again 15 minutes later by the scheduler, which is also what
  retries a failure. Until then the session's token gets a 401 `ACCOUNT_DELETED`, which tells the app that a
  `DELETE /me` whose answer got lost did work. Messaging someone who is gone is a 409 `ACCOUNT_DELETED`; `accountDeleted` on a thread says so upfront.
- Push notifications: `push/` is a reusable package that knows nothing about Coach (the linter enforces it);
  `internal/notification` decides what is sent. Messaging's `appendMessage` notifies the other side in the same
  transaction, so interests, bookings and cancellations are covered too. To notify about something that isn't a
  message, call `push.Service.Enqueue` with the transaction. It has its own SQL instead of sqlc, so it can be moved.
- Session reminders: `booking.Reminders` runs every 5 minutes and notifies both sides once, within the hour before a
  session, and asks the learner for a rating after their first session with a coach. It can only do so while the server is awake: on a free host that slept, the reminder comes late or not at all.
  So the app also schedules one on the phone, 45 minutes before. Both have the id from `reminderID`, with which `SessionSoon` takes the place
  of the phone's, and `SessionOff` takes it back when a session is cancelled or moved, with a push that shows nothing.
- A learner can ask to be told when a fully booked coach has a free time (`/coaches/{id}/free-time-alert`). `booking.Alerts` compares the
  requests with the free times every 5 minutes, tells each learner once and removes the request. Nothing else has to know about it.
- `GET /c/{id}` is the one web page here: what a shared link to a coach opens, with a button that opens the app
  (`coachapp://coach/{id}`) and a preview for chat apps. It lists the next free times of a coach who takes new coachees. Released apps share this address, so it can't change.
- A chat message is a text, a photo (`photoRef`), a time the coach suggests (`suggestedStartsAtEpochMs`) or one they take back, never two of them.
  A suggestion can be outside the coach's hours, but not at a time they closed, on a day off or during a session. It doesn't reserve
  the time; the learner books it like any other. `GET /coaches/{id}/suggested-slots` has the ones that can still be booked, and outside the hours only that learner can.
  The coach takes one back with another message (`withdrawnStartsAtEpochMs`), not by changing the first, because an open chat only fetches what is new. A photo's text is always "📷 Photo", which is what the inbox,
  the notification and older apps show, and what remains once the sender deletes their account.
- `seenUntilEpochMs` on a thread says up to which message the other side has seen it. Fetching the messages is what marks them as seen.
- What a coach knows about a learner (`/me/learners/{threadId}`, `internal/learner`): sessions so far and the coach's own
  note. Nobody else can read the note, the learner included, and it goes when either account is deleted.
  It comes with the `goal` from the learner's profile, which the coaches they have a conversation with can read.
  `GET /me/learners` lists everyone who booked the coach or whom they have a note about, with the next session and how many are unpaid.
- Practice tasks (`internal/practice`) are what a coach gives a learner to do between sessions, by conversation: `/threads/{id}/practice-tasks`
  for both, `/me/practice-tasks` for what a learner has left with all coaches. Only the coach adds and removes them, only the learner ticks them off.
  `/me/learners` counts what is left and what was done since the last session. The learner is notified of the first one within 10 minutes, the coach once everything is done. They go when either account is deleted.
- A coach in a list or on their page has `sessionsDone` and `peopleCoached`, counted from the bookings that took place, so nobody can make them up in their profile.
- `GET /coaches/search` (`internal/coach/search.go`) compares each word of the query with the name, subject, category, bio, place and packages
  of every listed coach, in Go like the ranking. Coaches with the most words win, those with them in the name or subject first; fillers such as "teacher" are ignored.
- Saved coaches (`/me/saved-coaches`, in `internal/coach`): at most 100 per learner, so the list is sent whole. A paused coach
  stays in it with `acceptingRequests` false.
- One review per coachee per coach, only once they share a thread. `GET .../reviews/mine` returns it. Posting again edits it (200).
  The displayed name is the coachee's profile name; `coacheeName` in the request is ignored.
  The coach can answer it (`PUT /me/reviews/{id}/reply`); editing the review removes the answer, which was to the old text.
  The request repeats the rating and comment the coach read, and is a 409 `REVIEW_CHANGED` if they are different by now.
  The coach is notified of a new or changed review, the learner of the first answer.

**Live-DB verification ran and found one real bug, now fixed.** Docker Desktop was too
unstable under memory pressure on the dev machine (competing with Android Studio + an
emulator) to use reliably, so this first live run used **native PostgreSQL for Windows**
instead — the no-installer zip binaries (no admin/service registration needed), extracted to
`%USERPROFILE%\sdk\pgsql`, data dir at `%USERPROFILE%\sdk\pgdata`, started manually on port
5433 with `--auth=trust` (matches `docker-compose.yml`'s port choice, so `DATABASE_URL` didn't
need to change):
```powershell
& "$env:USERPROFILE\sdk\pgsql\bin\pg_ctl.exe" -D "$env:USERPROFILE\sdk\pgdata" -l "$env:USERPROFILE\sdk\pg.log" -o "-p 5433" start
```
`docker compose up -d postgres` is still the primary documented path (README) for anyone with
headroom to run Docker Desktop — this is a fallback for exactly the situation this machine hit.

Migrations applied cleanly, `cmd/seed` ran cleanly, and hitting the live API surfaced a real
bug: **`GET /me` (and every other 🔒 route) returned a bare `403` with an empty body — not the
`{code,message}` 401 the guide's error contract (§8) requires — when no `Authorization` header
was sent at all.** Root cause: `internal/auth.Middleware()` used
`clerkhttp.RequireHeaderAuthorization`, which has its own hardcoded 403-empty-body response for
that specific case that bypasses the custom `AuthorizationFailureHandler` entirely. Fixed by
switching to `clerkhttp.WithHeaderAuthorization` (respects the custom handler) and letting
`syncUser`'s existing nil-claims check — already correct — handle the "no token" case. Verified
live: missing and invalid `Authorization` headers both now return a proper 401 JSON body. This
was the kind of bug that `go build`/`go vet`/`go test` structurally cannot catch (it's an
interaction between two SDK middleware layers, not a compile-time or unit-testable property) —
concrete evidence for why the live-DB step in the README isn't optional busywork.

Full plan with rationale: `C:\Users\Samarth\.claude\plans\quirky-weaving-cocoa.md` (only
readable from this machine, not part of the repo).

## Architecture

**Modular monolith.** One Go binary (`cmd/api`), one Postgres DB. Each `internal/<domain>`
package owns its own tables and only exposes a Go interface — no domain package reaches into
another's `repository.go` directly. This is what makes a future microservice split (if 1000
users becomes 1,000,000) a "lift a package out" job instead of a rewrite. At current scale,
splitting into real microservices would only add network hops and distributed-transaction
pain for no benefit — see e.g. the `threads` unique-constraint idempotency (§5.7 of the
guide), which needs one DB and one transaction to be correct.

**Why these tools:**
- **chi** router — stdlib-`net/http`-compatible middleware chain, no magic.
- **sqlc** + **pgx/v5** — hand-written SQL in `db/queries/*.sql`, sqlc generates typed Go into
  `internal/platform/db/sqlcgen` (gitignored generation output is NOT gitignored — it's
  checked in like any other generated-but-required code; run `sqlc generate` after editing
  any `.sql` file and commit the result). No ORM.
- **golang-migrate** — schema migrations in `db/migrations`, sequential numbered pairs
  (`NNNNNN_name.up.sql` / `.down.sql`).
- **Clerk** (not custom OTP/JWT) — owns phone+OTP sign-in and session tokens. The backend
  never touches SMS/OTP/JWT itself; it verifies Clerk session JWTs and lazily mirrors identity
  into a local `users` table. See `internal/auth`.

## Identity model (important, non-obvious)

Clerk owns *authentication*. This backend owns *authorization/roles* — Clerk has no concept
of "coach vs coachee." The flow:

1. Client authenticates with Clerk directly (not through this backend).
2. Client sends the Clerk session JWT as `Authorization: Bearer <token>` on every API call.
3. `internal/auth.Repository.Middleware()` verifies the JWT via the Clerk SDK
   (`clerkhttp.RequireHeaderAuthorization`), then looks up a local `users` row by
   `clerk_user_id`.
4. **First time we see a given `clerk_user_id`**: call the Clerk Backend API
   (`user.Client.Get`) to fetch their phone number, then insert the local `users` row. Every
   request after that is a plain indexed read — we do not call Clerk's API per-request.
5. `POST /me/role` adds a row to `user_roles` (a user can hold both COACH and COACHEE —
   guide §4 flags this as a required future case, so it's modeled as a set from day one, not
   a single enum column, even though the client only asks for one active role today).

Any domain package that needs "who is calling" chains `authRepo.Middleware()` in front of its
routes and reads `auth.UserFromContext(ctx)`. Nobody else imports the Clerk SDK or touches the
`users`/`user_roles` tables directly — that's `internal/auth`'s job alone.

## External services (see `.env.example` for the env vars)

All accounts are free-tier / GitHub Student Pack — **nothing paid for in this project.**

| Service | Used for | Wired in code? |
|---|---|---|
| Clerk | Auth (phone OTP, session JWTs) | Yes — `internal/auth` |
| Neon | Postgres (hosted preprod/prod) | Yes — just `DATABASE_URL` |
| (none) | Photos in local dev | `storage.Disk`, a folder on disk, when `S3_BUCKET` is blank and `APP_ENV=local` |
| Neon Object Storage | Photos, hosted (S3-compatible, no payment card) | Yes — any S3-compatible service works, only the `S3_*` values change |
| Sentry | Error tracking | Yes — no-ops if `SENTRY_DSN` unset |
| ConfigCat | Feature flags | Yes — `internal/platform/featureflag`, no-ops if `CONFIGCAT_SDK_KEY` unset |
| MSG91 | Future non-auth SMS (e.g. lead notifications) | **No** — key is reserved/documented only, Clerk owns all OTP delivery in v1 |
| Firebase Cloud Messaging | Push notifications | Yes, in `push/`; off if `FCM_SERVICE_ACCOUNT_JSON` is unset |
| New Relic | APM | **No** — no license key on hand, no clear v1 need alongside Sentry |
| Zyte | Web scraping | **No** — no identified use case for this backend |
| testmail.app | Email testing | **No** — app auth is phone-based, not email |

Real secret values live only in the user's local `.env` (gitignored) and in the hosting
platform's env var UI (Render dashboard). Never in this repo, never in a commit.

## Local dev

```
cp .env.example .env      # fill in CLERK_SECRET_KEY at minimum
docker compose up -d postgres
go run ./cmd/api          # applies pending migrations first
```

Toolchain on this machine was installed by hand (not via winget — that hung on a UAC prompt
it couldn't show headlessly) into `%USERPROFILE%\sdk\go` and `%USERPROFILE%\go\bin`, added to
the user PATH. `go`, `sqlc`, `migrate` all live there.

## Tests

Anything that depends on SQL, a constraint, a transaction or more than one domain gets a test in
`internal/apitest`: real router, real Clerk JWT verification (local key), real Postgres via
`internal/platform/db/dbtest`. Set `TEST_DATABASE_URL` or these are skipped (CI fails instead).
Fakes are for handler validation only; they passed while the core flow was broken.

## Photos

The database holds photo *keys* (`media/{ownerID}/{photoID}.jpg`), never URLs. `storage.Refs` builds
the URL on the way out and, on the way in, accepts only a photo the caller uploaded. Any new photo
column must go through it both ways. A ref starting with `/` is relative to the API's base URL.

## Conventions for new domain PRs

Each `internal/<domain>` package: `routes.go` (implements
`httpserver.RouteRegistrar.RegisterRoutes(r chi.Router)`), `handler.go`, `service.go` (only if
there's real business logic beyond CRUD — don't add an empty pass-through layer),
`repository.go` (wraps `sqlcgen.Queries`), `*_test.go`. All error responses go through
`internal/platform/apierror` — never write a raw `http.Error` or ad-hoc JSON error body, the
client depends on the `{code, message}` shape (guide §8).

Full DTO field names/types/nullability rules are in the guide §3 — match them exactly, the
client's JSON decoding is not forgiving of renames.

**Pagination convention** (guide §9 — every list endpoint needs this before real data volume
hits it): query params `limit` (default 20, max 100) and `offset` (default 0). Response
envelope for any paginated list: `{"items": [...], "total": N}`. This is a deliberate
divergence from the mock's raw-array return — flagged, not silently absorbed, per the guide's
own instruction (§1). Non-paginated small lists (e.g. `GET /categories`) stay raw arrays.

**Ownership boundary example**: `internal/coach` owns `coach_profiles` and everything
FK'd to it (`coaches_media`, `certifications`, `session_packages`, `session_days`,
`coach_categories`). `internal/review` and `internal/interest` own `reviews`/`interests`
respectively but *read* `coach_profiles` (for coach existence checks, aggregate rating/count
joins) — that's fine, the DB is shared; what's not fine is one domain's Go code importing
another domain's `repository.go` types. If two domains need the same data, either query it
independently (cheap, no coupling) or it belongs in a shared platform package.

**Migrations owned per-domain**: PR1 laid down the base schema. If a domain PR needs an
additional column/table beyond that (e.g. a `coach_profiles.is_featured` flag), add a new
sequential migration file — don't edit an already-applied migration. The API applies pending
migrations when it starts, hosted ones included, while the previous version is still serving, so a
migration must not break the code that is live. Run `sqlc generate` after
any query/schema change, then `go build ./... && go vet ./...` before considering the PR done.

**Auth in handlers**: never trust a client-supplied field for "who is the caller" (e.g. a
`senderIsCoach` boolean in a message body) — derive it from `auth.UserFromContext(ctx)` plus
whatever the DB says about the caller's relationship to the resource (thread participant,
resource owner, etc.). The client can lie in a request body; it can't lie about which Clerk
session it holds.
