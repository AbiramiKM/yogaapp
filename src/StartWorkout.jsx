import { useEffect, useRef, useState } from 'react';
import { StopWorkout } from './WorkoutPlayer.jsx';
import { createSessionControls, createStarter } from './session.js';

/** The Start button, and what to do when another workout is unfinished. */
export default function StartWorkout({ workoutVersionId, onNavigate, onProblem }) {
  const [isBusy, setIsBusy] = useState(false);
  const [isUnsynced, setIsUnsynced] = useState(false);
  const [message, setMessage] = useState('');
  const [active, setActive] = useState(null);
  const isShown = useRef(true);
  const [start] = useState(() => createStarter({ storage: window.sessionStorage }));
  const [controls] = useState(() => createSessionControls({
    // Once the other workout has ended, Start is offered again.
    onSession: (session) => setActive(session.status === 'abandoned' || session.status === 'completed' ? null : session),
    onMessage: setMessage,
    onBusy: setIsBusy,
    onUnsynced: setIsUnsynced,
    onProblem,
  }));

  useEffect(() => {
    isShown.current = true;
    return () => { isShown.current = false; };
  }, []);

  async function handleStart() {
    setIsBusy(true);
    setMessage('');
    const result = await start(workoutVersionId);
    // Leaving the page must not be followed by a jump to the player.
    if (!result || !isShown.current) return;
    setIsBusy(false);
    if (result.session) onNavigate({ name: 'session', id: result.session.id });
    else if (result.active) setActive(result.active);
    else if (result.message) setMessage(result.message);
    else onProblem(result.problem);
  }

  return (
    <div className="wk-controls">
      {message && <p className="wk-error" role="alert">{message}</p>}
      {active ? (
        <section className="hd-card wk-message" role="alert">
          <h2>You have an unfinished workout</h2>
          <p>{active.workout.title}, exercise {active.currentPosition} of {active.stepCount}. Finish or stop it before starting another.</p>
          <button className="hd-primary-button" type="button" disabled={isBusy} onClick={() => onNavigate({ name: 'session', id: active.id })}>Continue it</button>
          {isUnsynced && <button className="hd-secondary-button" type="button" disabled={isBusy} onClick={controls.recheck}>Check again</button>}
          <StopWorkout disabled={isBusy || isUnsynced} onStop={() => controls.change(active, 'abandon')} />
        </section>
      ) : (
        <button className="hd-primary-button" type="button" disabled={isBusy} onClick={handleStart}>
          {isBusy ? 'Starting…' : 'Start workout'}
        </button>
      )}
    </div>
  );
}
