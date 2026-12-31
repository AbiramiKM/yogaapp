# Go API and Neon Postgres

The frontend remains a Vite app. Vercel serves the Go handlers in `api/` for Google OAuth sessions and onboarding profile storage. The handlers require a Neon PostgreSQL database supplied as `DATABASE_URL`.

## Required environment variables

- `DATABASE_URL`: Neon PostgreSQL connection string. Prefer Neon’s pooled connection string for serverless functions.
- `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URI`: Google web OAuth client settings.
- `AUTH_SESSION_SECRET`: at least 32 random bytes, used to sign the HttpOnly session cookie.
- `APP_URL`: public app origin used after OAuth callback.

## Provision and migrate

Connect a Neon database integration to the Vercel project and make `DATABASE_URL` available in the environments you use. Then, with that variable set locally, run:

```sh
go run ./cmd/migrate
```

Migrations are applied in filename order and recorded in `schema_migrations`; rerunning the command is safe. The initial migration creates users, Google identities, and validated onboarding profiles.

## API routes

- `GET /api/auth/google/start`: starts the OAuth authorization-code flow.
- `GET /api/auth/google/callback`: validates OAuth state, reads Google’s verified profile, stores the user, and sets a signed session cookie.
- `GET /api/auth/google/me`: returns the current session user.
- `POST /api/auth/google/logout`: clears the session cookie.
- `GET /api/onboarding`: returns the signed-in user’s profile or `{ "profile": null }`.
- `PUT /api/onboarding`: validates and saves a profile; BMI is calculated by the server. Saving a minor's profile clears any adult confirmation.
- `POST /api/onboarding/adult-confirmation`: records `{ "confirmed": true }` from a signed-in adult. This is self-attestation, not age verification.
- `GET /api/workouts`: lists published workouts; `?category=yoga` or `?category=strength` filters them.
- `GET /api/workouts/{id}`: returns one published workout with its exercises. `{id}` is the workout's UUID, not its slug. `vercel.json` rewrites this path to `api/workouts.go`.

- `POST /api/workout-sessions`: starts a session, with `{ "workoutVersionId", "startRequestId" }`.
- `GET /api/workout-sessions/active`: returns the in-progress or paused session, or `{ "session": null }`.
- `GET /api/workout-sessions/{id}`: returns one of the user's sessions with its exercises.
- `POST /api/workout-sessions/{id}/pause`
- `POST /api/workout-sessions/{id}/resume`
- `POST /api/workout-sessions/{id}/advance`: moves forward one exercise.
- `POST /api/workout-sessions/{id}/complete`: finishes from the last exercise, including when it is skipped.
- `POST /api/workout-sessions/{id}/abandon`

The five actions take `{ "revision": n }`. Full contract: [docs/workout-sessions-api.md](docs/workout-sessions-api.md). `vercel.json` rewrites the longer paths to `api/workout-sessions.go`.

Workout and session routes need migration `002` and a signed-in adult who has confirmed their age.

Routes that change something (`PUT`/`POST`) accept only requests from the app's own origin, and JSON bodies must be sent as `application/json`. New ones must call `auth.SameOrigin` and, with a body, `auth.JSONBody`.

The Vercel Go runtime is currently documented as Beta. See [Vercel’s Go runtime documentation](https://vercel.com/docs/functions/runtimes/go).

## Development workout content

Adds the drafts in `seed/` to a database on this machine. It refuses hosted databases.

```sh
DATABASE_URL='postgres://USER:PASSWORD@localhost:5432/day2oga_dev' go run ./cmd/seed
```

- Everything is an unreviewed draft, so users don't see it. Nothing is published and no video is referenced.
- It only inserts. An existing slug is left unchanged, so editing a seed file does not update rows already loaded.
- Sets and timings are placeholders. A qualified person must write and review the content before publication.
