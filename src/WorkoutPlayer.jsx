import { useEffect, useRef, useState } from 'react';
import { ViewLink, WorkoutPage, WorkoutRequestState } from './WorkoutExplore.jsx';
import { Exercise } from './WorkoutDetail.jsx';
import { createSessionControls, isFinished, isLastExercise } from './session.js';
import { fetchSession } from './sessionApi.js';
import { useWorkoutRequest } from './workoutApi.js';

/** Asks before stopping, because a stopped workout can't be resumed. */
export function StopWorkout({ disabled, onStop }) {
  const [isAsking, setIsAsking] = useState(false);
  const opener = useRef(null);
  const wasCancelled = useRef(false);

  // Keyboard focus goes back to where the question was opened from.
  useEffect(() => {
    if (!isAsking && wasCancelled.current) opener.current?.focus({ preventScroll: true });
    wasCancelled.current = false;
  }, [isAsking]);

  if (!isAsking) {
    return <button ref={opener} className="hd-secondary-button" type="button" disabled={disabled} onClick={() => setIsAsking(true)}>Stop workout</button>;
  }
  return (
    <div className="wk-confirm" role="group" aria-label="Stop this workout?">
      <p>Stop this workout? You can’t resume it afterwards.</p>
      <button className="hd-primary-button" type="button" disabled={disabled} onClick={() => { setIsAsking(false); onStop(); }}>Yes, stop it</button>
      <button className="hd-secondary-button" type="button" autoFocus onClick={() => { wasCancelled.current = true; setIsAsking(false); }}>Keep going</button>
    </div>
  );
}

function Finished({ session, onNavigate }) {
  const completed = session.status === 'completed';
  return (
    <section className="hd-card wk-message" role="status">
      <h2>{completed ? 'Workout complete' : 'Workout stopped'}</h2>
      <p>{completed ? `You reached the end of ${session.workout.title}.` : `You stopped ${session.workout.title} before the end.`}</p>
      <ViewLink className="hd-secondary-button" view={{ name: 'home' }} onNavigate={onNavigate}>Back to Home</ViewLink>
    </section>
  );
}

function Player({ initialSession, onProblem, onNavigate }) {
  const [session, setSession] = useState(initialSession);
  const [message, setMessage] = useState('');
  const [isBusy, setIsBusy] = useState(false);
  const [isUnsynced, setIsUnsynced] = useState(false);
  // Created once, so it remembers a request in flight. It only uses setters.
  const [controls] = useState(() => createSessionControls({
    onSession: setSession,
    onMessage: setMessage,
    onBusy: setIsBusy,
    onUnsynced: setIsUnsynced,
    onProblem,
  }));

  useEffect(() => {
    window.scrollTo(0, 0);
  }, [session.currentPosition, session.status]);

  // A button that is disabled or replaced during a change loses keyboard focus.
  // Give it to the main control, so the next key press still lands here.
  const bar = useRef(null);
  const hadFocus = useRef(false);
  useEffect(() => {
    if (isBusy || !hadFocus.current) return;
    hadFocus.current = false;
    if (document.activeElement === document.body) bar.current?.querySelector('.wk-primary')?.focus({ preventScroll: true });
  }, [isBusy]);

  if (isFinished(session)) {
    return (
      <>
        {message && <p className="wk-error" role="alert">{message}</p>}
        <Finished session={session} onNavigate={onNavigate} />
      </>
    );
  }

  const exercise = session.exercises.find(({ position }) => position === session.currentPosition);
  const isPaused = session.status === 'paused';
  const disabled = isBusy || isUnsynced;
  const act = (action) => {
    hadFocus.current = bar.current.contains(document.activeElement);
    controls.change(session, action);
  };

  return (
    <>
      <p className="wk-progress" role="status">
        Exercise {session.currentPosition} of {session.stepCount}{isPaused ? ' · Paused' : ''}
      </p>
      {exercise && <ol className="wk-exercises"><Exercise exercise={exercise} /></ol>}
      <div className="wk-controls wk-player-controls" ref={bar} role="group" aria-label="Workout controls">
        {message && <p className="wk-error" role="alert">{message}</p>}
        {isUnsynced && <button className="hd-primary-button wk-wide" type="button" disabled={isBusy} onClick={controls.recheck}>Check again</button>}
        {isPaused ? (
          <button className="hd-primary-button wk-primary" type="button" disabled={disabled} onClick={() => act('resume')}>Resume</button>
        ) : (
          <>
            <button className="hd-primary-button wk-primary" type="button" disabled={disabled} onClick={() => act(isLastExercise(session) ? 'complete' : 'advance')}>
              {isLastExercise(session) ? 'Complete workout' : 'Next exercise'}
            </button>
            <button className="hd-secondary-button" type="button" disabled={disabled} onClick={() => act('pause')}>Pause</button>
          </>
        )}
        <StopWorkout disabled={disabled} onStop={() => act('abandon')} />
      </div>
    </>
  );
}

export default function WorkoutPlayer({ brand, id, onNavigate, onAccessProblem }) {
  const request = useWorkoutRequest(fetchSession, id, onAccessProblem);

  return (
    <WorkoutPage brand={brand} title={request.data?.workout.title ?? 'Workout'} onNavigate={onNavigate}>
      {request.data ? (
        <Player initialSession={request.data} onProblem={request.setProblem} onNavigate={onNavigate} />
      ) : (
        <WorkoutRequestState request={request} loadingText="Loading your workout…" onNavigate={onNavigate} />
      )}
    </WorkoutPage>
  );
}
