import { readCookie, SESSION_COOKIE, verifySession } from '../../../lib/googleAuth.js';

export default function handler(req, res) {
  if (req.method !== 'GET') {
    res.setHeader('Allow', 'GET');
    return res.status(405).json({ error: 'Method not allowed' });
  }
  res.setHeader('Cache-Control', 'no-store');
  const user = verifySession(readCookie(req, SESSION_COOKIE));
  return res.status(user ? 200 : 401).json({ user });
}
