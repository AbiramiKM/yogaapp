import { changeSession, fetchSession, startSession } from './sessionApi.js';

// After these the request may or may not have been saved.
const UNCERTAIN = new Set(['network', 'invalid_response', 'sessions_unavailable', 'eligibility_unavailable']);

// Refusals that come with the session as it is now.
const CONFLICTS = {
  revision_conflict: 'This workout was updated somewhere else. Here is where it is now.',
  session_finished: 'This workout has already ended.',
  session_paused: 'This workout is paused. Resume it to carry on.',
  session_not_paused: 'This workout is already running.',
  at_last_exercise: 'You’re on the last exercise.',
  not_at_last_exercise: 'There are more exercises to go.',
};

export const MESSAGES = {
  notSaved: 'We couldn’t save that. Please try again.',
  recovered: 'The connection dropped, but your change was saved.',
  unknown: 'We couldn’t check whether that was saved. Check your connection, then check again.',
  startFailed: 'We couldn’t start the workout. Please try again.',
  unavailable: 'This workout can’t be started because some of its content has been withdrawn.',
};

function codeOf(error) {
  return error?.code ?? 'invalid_response';
}

export function isFinished(session) {
  return session.status === 'completed' || session.status === 'abandoned';
}

export function isLastExercise(session) {
  return session.currentPosition >= session.stepCount;
}

/**
 * Changes a session, one request at a time.
 *
 * onSession receives the newest known state. onMessage explains anything
 * unexpected. onUnsynced(true) means the saved state is unknown, so nothing may
 * be changed until recheck succeeds. onProblem receives codes that need another
 * screen, such as lost sign-in or eligibility.
 */
export function createSessionControls({ onSession, onMessage, onBusy, onUnsynced, onProblem, api = { changeSession, fetchSession } }) {
  let busy = false;
  let pending = null;

  async function exclusively(task) {
    if (busy) return;
    busy = true;
    onBusy(true);
    onMessage('');
    try {
      await task();
    } finally {
      busy = false;
      onBusy(false);
    }
  }

  // Reads the session to find out what happened to the pending change.
  async function reconcile() {
    const { id, revision } = pending;
    try {
      const current = await api.fetchSession(id);
      pending = null;
      onUnsynced(false);
      onSession(current);
      onMessage(current.revision > revision ? MESSAGES.recovered : MESSAGES.notSaved);
    } catch (error) {
      if (UNCERTAIN.has(codeOf(error))) {
        onUnsynced(true);
        onMessage(MESSAGES.unknown);
      } else {
        pending = null;
        onProblem(codeOf(error));
      }
    }
  }

  return {
    change: (session, action) => exclusively(async () => {
      if (pending) return;
      try {
        onSession(await api.changeSession(session.id, action, session.revision));
      } catch (error) {
        const code = codeOf(error);
        if (CONFLICTS[code] && error.session) {
          onSession(error.session);
          onMessage(CONFLICTS[code]);
        } else if (UNCERTAIN.has(code)) {
          pending = { id: session.id, revision: session.revision };
          await reconcile();
        } else {
          onProblem(code);
        }
      }
    }),
    recheck: () => exclusively(async () => {
      if (pending) await reconcile();
    }),
  };
}

/**
 * Starts workouts. The request ID is kept until the outcome is known, also
 * across a refresh, so that retrying cannot start a second session.
 */
export function createStarter({ storage, newId = () => crypto.randomUUID(), api = { startSession } }) {
  let busy = false;
  const key = (versionId) => `dayoga.startRequest.${versionId}`;

  async function attempt(versionId) {
    let requestId = storage.getItem(key(versionId));
    if (!requestId) {
      requestId = newId();
      storage.setItem(key(versionId), requestId);
    }
    try {
      const session = await api.startSession(versionId, requestId);
      storage.removeItem(key(versionId));
      return session;
    } catch (error) {
      if (!UNCERTAIN.has(codeOf(error))) storage.removeItem(key(versionId));
      throw error;
    }
  }

  /** Resolves to {session}, {active}, {message} or {problem}; undefined while busy. */
  return async function start(versionId) {
    if (busy) return undefined;
    busy = true;
    try {
      let session = await attempt(versionId);
      // A kept ID can belong to a session that has since ended.
      if (isFinished(session)) session = await attempt(versionId);
      return { session };
    } catch (error) {
      const code = codeOf(error);
      if (code === 'active_session_exists' && error.session) return { active: error.session };
      if (code === 'workout_unavailable') return { message: MESSAGES.unavailable };
      if (UNCERTAIN.has(code) || code === 'start_request_reused') return { message: MESSAGES.startFailed };
      return { problem: code };
    } finally {
      busy = false;
    }
  };
}
