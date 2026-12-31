import { useEffect, useState } from 'react';

const UUID_PATTERN = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

export const WORKOUT_CATEGORIES = [
  { id: 'yoga', label: 'Yoga' },
  { id: 'strength', label: 'Strength' },
];

// Views shown to a signed-in user live in the query string, so refresh, direct
// links and the browser's Back and Forward buttons all work.
export function readView(search) {
  const params = new URLSearchParams(search);
  const view = params.get('view');
  if (view === 'explore') {
    return { name: 'explore', category: params.get('category') === 'strength' ? 'strength' : 'yoga' };
  }
  if (view === 'workout') return { name: 'workout', id: params.get('id') ?? '' };
  if (view === 'profile') return { name: 'profile' };
  if (view === 'session') return { name: 'session', id: params.get('id') ?? '' };
  return { name: 'home' };
}

export function getViewUrl({ name, category = 'yoga', id = '' }) {
  if (name === 'explore') return `/?view=explore&category=${category}`;
  if (name === 'workout') return `/?view=workout&id=${encodeURIComponent(id)}`;
  if (name === 'profile') return '/?view=profile';
  if (name === 'session') return `/?view=session&id=${encodeURIComponent(id)}`;
  return '/';
}

// code is the API's own error code, or 'network' / 'invalid_response'.
// session is the current state, which some workout session refusals include.
export class ApiError extends Error {
  constructor(code, session) {
    super(code);
    this.code = code;
    this.session = session;
  }
}

export async function request(url, options) {
  let response;
  let body;
  try {
    response = await fetch(url, { credentials: 'same-origin', ...options });
    body = await response.json();
  } catch {
    throw new ApiError(response ? 'invalid_response' : 'network');
  }
  if (response.status === 401) throw new ApiError('authentication_required');
  if (!response.ok) throw new ApiError(body?.code ?? 'invalid_response', body?.session);
  return body;
}

export async function fetchWorkouts(category, signal) {
  const body = await request(`/api/workouts?category=${category}`, { signal });
  if (!Array.isArray(body?.workouts)) throw new ApiError('invalid_response');
  return body.workouts;
}

export async function fetchWorkout(id, signal) {
  // Only the UUID identifies a workout; anything else cannot exist.
  if (!UUID_PATTERN.test(id)) throw new ApiError('invalid_workout_id');
  const body = await request(`/api/workouts/${id}`, { signal });
  if (!Array.isArray(body?.workout?.exercises)) throw new ApiError('invalid_response');
  return body.workout;
}

export async function confirmAdult() {
  const body = await request('/api/onboarding/adult-confirmation', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ confirmed: true }),
  });
  if (!body?.adultConfirmedAt) throw new ApiError('invalid_response');
}

/**
 * Loads data for `key` and again whenever it changes. Problems that belong to
 * another screen (signing in, onboarding) go to onAccessProblem; the rest are
 * returned as `problem`. `setProblem` lets a follow-up request replace it.
 */
export function useWorkoutRequest(load, key, onAccessProblem) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState(null);

  function setProblem(code) {
    if (code === 'authentication_required' || code === 'profile_required') onAccessProblem(code);
    else setResult({ key, problem: code });
  }

  useEffect(() => {
    const controller = new AbortController();
    setResult(null);
    load(key, controller.signal).then(
      (data) => {
        if (!controller.signal.aborted) setResult({ key, data });
      },
      (error) => {
        if (!controller.signal.aborted) setProblem(error instanceof ApiError ? error.code : 'invalid_response');
      },
    );
    return () => controller.abort();
  }, [key, attempt]);

  // A result for a previous key must never appear under the new one.
  const current = result?.key === key ? result : null;
  return {
    data: current?.data,
    problem: current?.problem,
    isLoading: !current,
    retry: () => setAttempt((count) => count + 1),
    setProblem,
  };
}
