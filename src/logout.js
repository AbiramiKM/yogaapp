export const LOGOUT_ERROR = 'We couldn’t log you out. You’re still signed in. Check your connection and try again.';

const TIMEOUT_MS = 15000;

/** True only when the server confirms that it cleared the session. */
export async function requestLogout(fetchImpl = fetch) {
  try {
    const response = await fetchImpl('/api/auth/google/logout', {
      method: 'POST',
      credentials: 'same-origin',
      // A request that never answers must not leave the button disabled.
      signal: AbortSignal.timeout(TIMEOUT_MS),
    });
    if (response.status !== 200) return false;
    return (await response.json())?.ok === true;
  } catch {
    return false;
  }
}

/** Returns a logout action that sends one request at a time. */
export function createLogout({ onPending, onError, onSuccess, fetchImpl }) {
  let pending = false;
  return async function logout() {
    if (pending) return;
    pending = true;
    onError('');
    onPending(true);
    const confirmed = await requestLogout(fetchImpl);
    pending = false;
    onPending(false);
    if (confirmed) onSuccess();
    else onError(LOGOUT_ERROR);
  };
}
