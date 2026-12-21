# Google OAuth setup

Create a **Web application** OAuth client in Google Cloud.

Authorized JavaScript origins:

- `https://yogaapp-lime.vercel.app`
- `http://localhost:3000` when using `vercel dev`

Authorized redirect URIs:

- `https://yogaapp-lime.vercel.app/api/auth/google/callback`
- `http://localhost:3000/api/auth/google/callback` when using `vercel dev`

The Vite-only dev server (`npm run dev`, port 5173) does not run the OAuth API functions. Use `npx vercel dev` to test OAuth locally.

Add these variables to the Vercel project for Production (and Preview/Development when needed):

- `APP_URL=https://yogaapp-lime.vercel.app`
- `GOOGLE_CLIENT_ID` from the Google OAuth client
- `GOOGLE_CLIENT_SECRET` from the Google OAuth client; keep it server-side
- `GOOGLE_REDIRECT_URI=https://yogaapp-lime.vercel.app/api/auth/google/callback`
- `AUTH_SESSION_SECRET` set to a long random value (for example, generate one with `openssl rand -base64 32`)

After saving the values, redeploy the project. The login button redirects to Google, the callback checks OAuth state, exchanges the authorization code on the server, verifies the Google profile, and creates a signed HTTP-only session cookie.
