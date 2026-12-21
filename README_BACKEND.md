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
- `PUT /api/onboarding`: validates and saves a profile; BMI is calculated by the server.

The Vercel Go runtime is currently documented as Beta. See [Vercel’s Go runtime documentation](https://vercel.com/docs/functions/runtimes/go).
