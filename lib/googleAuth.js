import { createHmac, randomBytes, timingSafeEqual } from 'node:crypto';

export const GOOGLE_REDIRECT_URI = process.env.GOOGLE_REDIRECT_URI;
export const SESSION_COOKIE = 'dayoga_session';
export const STATE_COOKIE = 'dayoga_oauth_state';
const SESSION_MAX_AGE = 60 * 60 * 24 * 7;

export function cookieOptions(req, maxAge) {
  const secure = req.headers['x-forwarded-proto'] === 'https' || process.env.NODE_ENV === 'production';
  return `Path=/; HttpOnly; SameSite=Lax; Max-Age=${maxAge}${secure ? '; Secure' : ''}`;
}

export function readCookie(req, name) {
  const cookieHeader = req.headers.cookie ?? '';
  for (const part of cookieHeader.split(';')) {
    const separator = part.indexOf('=');
    if (separator < 0) continue;
    if (part.slice(0, separator).trim() === name) return decodeURIComponent(part.slice(separator + 1).trim());
  }
  return null;
}

function sign(value) {
  const secret = process.env.AUTH_SESSION_SECRET;
  if (!secret) throw new Error('AUTH_SESSION_SECRET is not configured');
  return createHmac('sha256', secret).update(value).digest('base64url');
}

export function createSession(user) {
  const payload = Buffer.from(JSON.stringify({
    sub: user.sub,
    email: user.email,
    name: user.name ?? '',
    picture: user.picture ?? '',
    exp: Math.floor(Date.now() / 1000) + SESSION_MAX_AGE,
  })).toString('base64url');
  return `${payload}.${sign(payload)}`;
}

export function verifySession(value) {
  if (!value || !value.includes('.')) return null;
  const separator = value.lastIndexOf('.');
  const payload = value.slice(0, separator);
  const signature = value.slice(separator + 1);
  let expected;
  try {
    expected = sign(payload);
  } catch {
    return null;
  }
  const actualBuffer = Buffer.from(signature);
  const expectedBuffer = Buffer.from(expected);
  if (actualBuffer.length !== expectedBuffer.length || !timingSafeEqual(actualBuffer, expectedBuffer)) return null;
  try {
    const session = JSON.parse(Buffer.from(payload, 'base64url').toString('utf8'));
    if (!session.sub || !session.email || session.exp <= Math.floor(Date.now() / 1000)) return null;
    return { sub: session.sub, email: session.email, name: session.name, picture: session.picture };
  } catch {
    return null;
  }
}

export function newState() {
  return randomBytes(32).toString('base64url');
}

export function clearCookie(req, name) {
  return `${name}=; ${cookieOptions(req, 0)}`;
}
