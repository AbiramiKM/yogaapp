import { useEffect, useRef } from 'react';
import AdultConfirmation from './AdultConfirmation.jsx';
import { BottomNavigation, PoseIllustration, useNotice } from './HomeDashboard.jsx';
import { WORKOUT_EXPERIENCE_OPTIONS } from './utils/workoutExperience.js';
import { WORKOUT_CATEGORIES, fetchWorkouts, getViewUrl, useWorkoutRequest } from './workoutApi.js';
import './Workouts.css';

const CATEGORY_POSES = { yoga: 'seated', strength: 'plank' };

export function getCategoryLabel(category) {
  return WORKOUT_CATEGORIES.find(({ id }) => id === category)?.label ?? category;
}

/** A real link, so it can also be opened in a new tab. */
export function ViewLink({ view, onNavigate, children, ...props }) {
  function handleClick(event) {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    onNavigate(view);
  }
  return <a href={getViewUrl(view)} onClick={handleClick} {...props}>{children}</a>;
}

/** Page frame shared by Explore, Workout Detail and Profile. */
export function WorkoutPage({ brand, title, current = 'explore', onNavigate, children }) {
  const [notice, showNotice] = useNotice();
  const headingRef = useRef(null);

  // The control that opened this page is gone, so start from its heading.
  useEffect(() => {
    headingRef.current.focus({ preventScroll: true });
  }, []);

  return (
    <div className="home-dashboard workouts">
      <main className="hd-content">
        <header className="hd-header">
          {brand}
          <h1 className="wk-title" ref={headingRef} tabIndex={-1}>{title}</h1>
        </header>
        {children}
      </main>
      <BottomNavigation current={current} notice={notice} onNavigate={onNavigate} onUnavailable={showNotice} />
    </div>
  );
}

/** Loading, eligibility and error states shared by both pages. */
export function WorkoutRequestState({ request, loadingText, onNavigate }) {
  const { isLoading, problem, retry, setProblem } = request;
  if (isLoading) return <p className="wk-loading" role="status">{loadingText}</p>;
  if (problem === 'adult_confirmation_required') return <AdultConfirmation onConfirmed={retry} onRefused={setProblem} />;
  if (problem === 'adults_only') {
    return (
      <section className="hd-card wk-message" role="alert">
        <h2>Workouts are for adults only</h2>
        <p>Workouts in daY²oga are only available to people aged 18 or older.</p>
        <ViewLink className="hd-secondary-button" view={{ name: 'home' }} onNavigate={onNavigate}>Back to Home</ViewLink>
      </section>
    );
  }
  if (problem === 'workout_not_found' || problem === 'invalid_workout_id') {
    return (
      <section className="hd-card wk-message" role="alert">
        <h2>Workout not found</h2>
        <p>This workout doesn’t exist or is no longer available.</p>
        <ViewLink className="hd-secondary-button" view={{ name: 'explore' }} onNavigate={onNavigate}>Explore workouts</ViewLink>
      </section>
    );
  }
  if (problem === 'session_not_found' || problem === 'invalid_session_id') {
    return (
      <section className="hd-card wk-message" role="alert">
        <h2>Workout session not found</h2>
        <p>We couldn’t find this workout among yours.</p>
        <ViewLink className="hd-secondary-button" view={{ name: 'home' }} onNavigate={onNavigate}>Back to Home</ViewLink>
      </section>
    );
  }
  return (
    <section className="hd-card wk-message" role="alert">
      <h2>Something went wrong</h2>
      <p>{problem === 'network' ? 'We couldn’t reach daY²oga. Check your connection and try again.' : 'We couldn’t load this right now. Please try again.'}</p>
      <button className="hd-primary-button" type="button" onClick={retry}>Try again</button>
    </section>
  );
}

export function WorkoutFacts({ workout }) {
  const level = WORKOUT_EXPERIENCE_OPTIONS.find(({ id }) => id === workout.level)?.label ?? workout.level;
  return (
    <ul className="wk-facts">
      <li>{level}</li>
      <li>{workout.plannedMinutes} min planned</li>
      <li>{workout.stepCount} {workout.stepCount === 1 ? 'exercise' : 'exercises'}</li>
    </ul>
  );
}

function WorkoutCard({ workout, onNavigate }) {
  return (
    <li className="hd-card wk-card">
      <h2>
        <ViewLink className="wk-card-link" view={{ name: 'workout', id: workout.id }} onNavigate={onNavigate}>{workout.title}</ViewLink>
      </h2>
      <p>{workout.description}</p>
      <WorkoutFacts workout={workout} />
      {!workout.canStart && <p className="wk-unavailable">Currently unavailable to start</p>}
    </li>
  );
}

export default function WorkoutExplore({ brand, category, onNavigate, onAccessProblem }) {
  const request = useWorkoutRequest(fetchWorkouts, category, onAccessProblem);
  const label = getCategoryLabel(category);

  return (
    <WorkoutPage brand={brand} title="Explore workouts" onNavigate={onNavigate}>
      <nav className="wk-categories" aria-label="Workout categories">
        {WORKOUT_CATEGORIES.map(({ id, label: name }) => (
          <ViewLink
            className={`wk-category hd-tint-${id}`}
            view={{ name: 'explore', category: id }}
            onNavigate={onNavigate}
            aria-current={id === category ? 'true' : undefined}
            key={id}
          >
            <PoseIllustration pose={CATEGORY_POSES[id]} />
            <span>{name}</span>
          </ViewLink>
        ))}
      </nav>
      {!request.data ? (
        <WorkoutRequestState request={request} loadingText={`Loading ${label.toLowerCase()} workouts…`} onNavigate={onNavigate} />
      ) : request.data.length === 0 ? (
        <section className="hd-card wk-message" role="status">
          <h2>No {label.toLowerCase()} workouts are available yet</h2>
          <p>New workouts will appear here once they are published.</p>
        </section>
      ) : (
        <ul className="wk-list" aria-label={`${label} workouts`}>
          {request.data.map((workout) => <WorkoutCard workout={workout} onNavigate={onNavigate} key={workout.id} />)}
        </ul>
      )}
    </WorkoutPage>
  );
}
