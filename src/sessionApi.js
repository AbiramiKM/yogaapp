import { ApiError, request } from './workoutApi.js';

const TIMEOUT_MS = 15000;
const ROOT = '/api/workout-sessions';

function post(url, body) {
  return request(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    // A request that never answers must not leave the buttons disabled.
    signal: AbortSignal.timeout(TIMEOUT_MS),
  });
}

function requireSession(body) {
  const session = body?.session;
  if (!session?.id || !Array.isArray(session.exercises)) throw new ApiError('invalid_response');
  return session;
}

export async function fetchSession(id, signal) {
  return requireSession(await request(`${ROOT}/${encodeURIComponent(id)}`, { signal }));
}

/** The unfinished session, or null. */
export async function fetchActiveSession(signal) {
  const body = await request(`${ROOT}/active`, { signal });
  if (body?.session === null) return null;
  return requireSession(body);
}

export async function startSession(workoutVersionId, startRequestId) {
  return requireSession(await post(ROOT, { workoutVersionId, startRequestId }));
}

/** action is pause, resume, advance, complete or abandon. */
export async function changeSession(id, action, revision) {
  return requireSession(await post(`${ROOT}/${encodeURIComponent(id)}/${action}`, { revision }));
}
