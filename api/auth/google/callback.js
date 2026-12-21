import { clearCookie, cookieOptions, createSession, readCookie, SESSION_COOKIE, STATE_COOKIE } from '../../../lib/googleAuth.js';

const APP_URL = process.env.APP_URL || 'https://yogaapp-lime.vercel.app';

function fail(res, reason) {
  res.writeHead(302, { Location: `${APP_URL}/?oauth=error&reason=${encodeURIComponent(reason)}`, 'Cache-Control': 'no-store' });
  return res.end();
}

export default async function handler(req, res) {
  if (req.method !== 'GET') {
    res.setHeader('Allow', 'GET');
    return res.status(405).send('Method not allowed');
  }
  const { code, state, error } = req.query;
  if (error) return fail(res, 'google_denied');
  if (!code || !state || !process.env.GOOGLE_CLIENT_ID || !process.env.GOOGLE_CLIENT_SECRET || !process.env.GOOGLE_REDIRECT_URI) {
    return fail(res, 'oauth_configuration');
  }

  const stateCookie = readCookie(req, STATE_COOKIE);
  if (!stateCookie || stateCookie !== state) return fail(res, 'invalid_state');
  res.setHeader('Set-Cookie', clearCookie(req, STATE_COOKIE));

  try {
    const tokenResponse = await fetch('https://oauth2.googleapis.com/token', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams({
        code: String(code),
        client_id: process.env.GOOGLE_CLIENT_ID,
        client_secret: process.env.GOOGLE_CLIENT_SECRET,
        redirect_uri: process.env.GOOGLE_REDIRECT_URI,
        grant_type: 'authorization_code',
      }),
    });
    const tokens = await tokenResponse.json();
    if (!tokenResponse.ok || !tokens.access_token) return fail(res, 'token_exchange');

    const profileResponse = await fetch('https://openidconnect.googleapis.com/v1/userinfo', {
      headers: { Authorization: `Bearer ${tokens.access_token}` },
    });
    const profile = await profileResponse.json();
    if (!profileResponse.ok || !profile.sub || !profile.email || profile.email_verified !== true) return fail(res, 'profile_lookup');

    const session = createSession({ sub: profile.sub, email: profile.email, name: profile.name, picture: profile.picture });
    res.setHeader('Set-Cookie', [
      clearCookie(req, STATE_COOKIE),
      `${SESSION_COOKIE}=${encodeURIComponent(session)}; ${cookieOptions(req, 60 * 60 * 24 * 7)}`,
    ]);
    res.writeHead(302, { Location: `${APP_URL}/?oauth=success`, 'Cache-Control': 'no-store' });
    return res.end();
  } catch {
    return fail(res, 'oauth_failed');
  }
}
