import { cookieOptions, newState, STATE_COOKIE } from '../../../lib/googleAuth.js';

export default function handler(req, res) {
  if (req.method !== 'GET') {
    res.setHeader('Allow', 'GET');
    return res.status(405).send('Method not allowed');
  }
  const { GOOGLE_CLIENT_ID, GOOGLE_REDIRECT_URI } = process.env;
  if (!GOOGLE_CLIENT_ID || !GOOGLE_REDIRECT_URI) {
    return res.status(503).send('Google OAuth is not configured. Add GOOGLE_CLIENT_ID and GOOGLE_REDIRECT_URI in Vercel.');
  }

  const state = newState();
  const authorization = new URL('https://accounts.google.com/o/oauth2/v2/auth');
  authorization.search = new URLSearchParams({
    client_id: GOOGLE_CLIENT_ID,
    redirect_uri: GOOGLE_REDIRECT_URI,
    response_type: 'code',
    scope: 'openid email profile',
    state,
    prompt: 'select_account',
  }).toString();
  res.setHeader('Set-Cookie', `${STATE_COOKIE}=${encodeURIComponent(state)}; ${cookieOptions(req, 600)}`);
  res.writeHead(302, { Location: authorization.toString(), 'Cache-Control': 'no-store' });
  return res.end();
}
