import { useEffect, useState } from 'react';
import './HomeDashboard.css';
import { fetchActiveSession } from './sessionApi.js';

// PREVIEW-ONLY sample content. None of this is the user's own data or activity,
// and the UI labels it as a sample. Replace it when real workouts exist.
const PREVIEW_DATA = {
  preference: 'both',
  durationMinutes: '20',
  workouts: {
    yoga: { title: 'Ground and breathe', description: 'Slow standing poses to loosen your hips and steady your balance.', pose: 'warrior' },
    strength: { title: 'Bodyweight basics', description: 'Squats, planks and lunges at a pace you control.', pose: 'squat' },
  },
  // Days from today that hold a workout. Onboarding asks how many days suit the
  // user, not which ones, so the spacing here is only illustrative.
  scheduleByAvailability: {
    '1_2_days': [0, 3],
    '3_4_days': [0, 2, 4],
    '5_6_days': [0, 1, 3, 4, 6],
    every_day: [0, 1, 2, 3, 4, 5, 6],
  },
  defaultAvailability: '3_4_days',
};

const CATEGORY_LABELS = { yoga: 'Yoga', strength: 'Strength' };

const EXPLORE_CARDS = [
  { category: 'yoga', title: 'Yoga', description: 'Flexibility, balance and mindful movement.', pose: 'seated' },
  { category: 'strength', title: 'Strength', description: 'Build strength using your own bodyweight.', pose: 'plank' },
];

// Original line figures in the same style as the login illustration.
const POSES = {
  warrior: {
    head: [160, 46],
    body: ['M160 70v42', 'M160 114l52 8v36', 'M160 114l-66 46'],
    arms: ['M104 78h112'],
    skin: ['M88 78h12', 'M220 78h12', 'M212 165h14', 'M90 164l-10 2'],
  },
  seated: {
    head: [160, 54],
    body: ['M160 80v50', 'M160 138l-46 12 54 13', 'M160 138l46 12-54 13'],
    arms: ['M158 86l-28 26-10 24', 'M162 86l28 26 10 24'],
    skin: ['M119 139l-3 5', 'M201 139l3 5'],
  },
  squat: {
    head: [168, 44],
    body: ['M154 72l-24 42', 'M130 116l50 8-22 36'],
    arms: ['M156 76l46 4'],
    skin: ['M206 80h12', 'M157 165h20'],
  },
  plank: {
    head: [244, 88],
    body: ['M216 102l-64 18', 'M152 120l-62 32'],
    arms: ['M216 106v46'],
    skin: ['M216 156v9h10', 'M86 155l-4 10'],
  },
};

// Items with a notice don't exist yet; the notice explains that.
const NAV_ITEMS = [
  { id: 'home', label: 'Home', icon: 'M4 11l8-7 8 7v9h-5v-6H9v6H4z' },
  { id: 'explore', label: 'Explore', icon: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM15.5 8.5l-2 5-5 2 2-5z' },
  { id: 'plans', label: 'Plans', notice: 'Plans are coming soon.', icon: 'M5 6h14v14H5zM5 10h14M9 3v4M15 3v4' },
  { id: 'progress', label: 'Progress', notice: 'Progress is coming soon.', icon: 'M5 20v-6M12 20V5M19 20v-9' },
  { id: 'profile', label: 'Profile', icon: 'M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM4.5 20.5c1-4 4-5.5 7.5-5.5s6.5 1.5 7.5 5.5' },
];

export function PoseIllustration({ pose }) {
  const { head, body, arms, skin } = POSES[pose];
  return (
    <svg className="hd-pose" viewBox="60 14 200 172" aria-hidden="true" focusable="false">
      <circle className="hd-pose-sun" cx="206" cy="62" r="30" />
      <path className="hd-pose-ground" d="M64 173h192" />
      {body.map((d) => <path className="hd-pose-body" d={d} key={d} />)}
      {arms.map((d) => <path className="hd-pose-arm" d={d} key={d} />)}
      {skin.map((d) => <path className="hd-pose-skin" d={d} key={d} />)}
      <circle className="hd-pose-head" cx={head[0]} cy={head[1]} r="13" />
    </svg>
  );
}

function buildWeek(preferences, today) {
  const preference = preferences.workoutPreference ?? PREVIEW_DATA.preference;
  const categories = CATEGORY_LABELS[preference] ? [preference] : ['yoga', 'strength'];
  const schedule = PREVIEW_DATA.scheduleByAvailability[preferences.weeklyAvailability ?? PREVIEW_DATA.defaultAvailability];

  return Array.from({ length: 7 }, (_, offset) => {
    const date = new Date(today.getFullYear(), today.getMonth(), today.getDate() + offset);
    const position = schedule.indexOf(offset);
    return { date, category: position === -1 ? null : categories[position % categories.length] };
  });
}

function getGreeting(hour) {
  if (hour < 12) return 'Good morning';
  if (hour < 18) return 'Good afternoon';
  return 'Good evening';
}

function UserAvatar({ name, picture }) {
  const [failedPicture, setFailedPicture] = useState(null);
  const style = { width: 32, height: 32, flex: 'none', borderRadius: '50%' };

  if (picture && picture !== failedPicture) {
    return <img src={picture} alt="Your profile picture" width="32" height="32" referrerPolicy="no-referrer" onError={() => setFailedPicture(picture)} style={{ ...style, objectFit: 'cover' }} />;
  }
  if (!name) return null;
  return (
    <span aria-hidden="true" style={{ ...style, display: 'grid', placeItems: 'center', background: 'var(--color-mark-light)', color: 'var(--color-ink)', fontSize: 14, fontWeight: 600 }}>
      {Array.from(name)[0].toUpperCase()}
    </span>
  );
}

// Uses the first word of the name, unless it is an initial or title such as
// "K." or "Dr.", in which case the full name is safer.
function getFirstName(fullName) {
  const first = fullName?.split(/\s+/)[0];
  return first && first.length > 1 && !first.includes('.') ? first : fullName;
}

function WelcomeHeader({ brand, user, today }) {
  const name = getFirstName(user?.name?.trim());
  return (
    <header className="hd-header">
      {brand}
      <div className="hd-welcome">
        <div style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
          <h1>{getGreeting(today.getHours())}{name && `, ${name}`}</h1>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginTop: 4 }}>
            <UserAvatar name={name} picture={user?.picture} />
            <p style={{ marginTop: 0 }}>{today.toLocaleDateString('en', { weekday: 'long', month: 'long', day: 'numeric' })}</p>
          </div>
        </div>
      </div>
    </header>
  );
}

function TodaysWorkoutCard({ category, duration, onBrowse }) {
  const workout = PREVIEW_DATA.workouts[category];
  return (
    <section className={`hd-card hd-today hd-tint-${category}`} aria-labelledby="hd-today-title">
      <div className="hd-today-art"><PoseIllustration pose={workout.pose} /></div>
      <div className="hd-today-copy">
        <div className="hd-section-heading">
          <h2 id="hd-today-title">Today’s workout</h2>
          <span className="hd-tag">Sample</span>
        </div>
        <h3>{workout.title}</h3>
        <p className="hd-meta">{CATEGORY_LABELS[category]}, {duration} minutes</p>
        <p>{workout.description}</p>
        <button className="hd-primary-button" type="button" onClick={onBrowse}>Browse workouts</button>
      </div>
    </section>
  );
}

function ExploreWorkoutCards({ onExplore }) {
  return (
    <section aria-labelledby="hd-explore-title">
      <div className="hd-section-heading"><h2 id="hd-explore-title">Explore workouts</h2></div>
      <div className="hd-explore-grid">
        {EXPLORE_CARDS.map(({ category, title, description, pose }) => (
          <article className={`hd-card hd-explore-card hd-tint-${category}`} key={category}>
            <div className="hd-explore-art"><PoseIllustration pose={pose} /></div>
            <div className="hd-explore-copy">
              <h3>{title}</h3>
              <p>{description}</p>
              <button className="hd-secondary-button" type="button" onClick={() => onExplore(category)}>
                Browse {title.toLowerCase()}
              </button>
            </div>
          </article>
        ))}
      </div>
    </section>
  );
}

function getPlanNote(isPersonalized, hasAvailability) {
  if (!isPersonalized) return 'An example of what your next 7 days could look like.';
  if (!hasAvailability) return 'An example of your next 7 days. You haven’t set your weekly availability, so the number of days is a sample.';
  return 'An example of your next 7 days, using your onboarding answers.';
}

function WeeklyPlan({ week, duration, isPersonalized, hasAvailability }) {
  return (
    <section aria-labelledby="hd-plan-title">
      <div className="hd-section-heading">
        <h2 id="hd-plan-title">Weekly plan</h2>
        <span className="hd-tag">Sample</span>
      </div>
      <p className="hd-section-note">{getPlanNote(isPersonalized, hasAvailability)}</p>
      <ol className="hd-card hd-week">
        {week.map(({ date, category }, index) => (
          <li className={`hd-day${category ? ` hd-day--${category}` : ''}`} key={date.getTime()}>
            <span className="hd-day-date">
              <span className="hd-day-name">{index === 0 ? 'Today' : date.toLocaleDateString('en', { weekday: 'short' })}</span>
              {' '}
              <span className="hd-day-number">{date.getDate()}</span>
            </span>
            <span className="hd-day-category">{category ? CATEGORY_LABELS[category] : 'Rest'}</span>
            {category && <span className="hd-day-duration">{duration} min</span>}
          </li>
        ))}
      </ol>
    </section>
  );
}

function ContinueWorkout({ workout, onContinue }) {
  return (
    <section className="hd-card hd-continue" aria-labelledby="hd-continue-title">
      <div>
        <h2 id="hd-continue-title">Continue workout</h2>
        <p>{workout.workout.title}, exercise {workout.currentPosition} of {workout.stepCount}{workout.status === 'paused' ? ', paused' : ''}</p>
      </div>
      <button className="hd-primary-button" type="button" onClick={onContinue}>Continue</button>
    </section>
  );
}

function WeeklyActivity({ completedWorkouts }) {
  return (
    <section aria-labelledby="hd-activity-title">
      <div className="hd-section-heading"><h2 id="hd-activity-title">Weekly activity</h2></div>
      <div className="hd-card hd-activity">
        {completedWorkouts.length === 0 ? (
          <>
            <h3>No workouts completed yet</h3>
            <p>Workouts you finish this week will show up here.</p>
          </>
        ) : (
          <ul>
            {completedWorkouts.map((workout) => <li key={workout.id}>{workout.title}, {workout.minutes} min</li>)}
          </ul>
        )}
      </div>
    </section>
  );
}

/** A short message that disappears by itself. */
export function useNotice() {
  const [notice, setNotice] = useState(null);

  useEffect(() => {
    if (!notice) return undefined;
    const timeoutId = window.setTimeout(() => setNotice(null), 4000);
    return () => window.clearTimeout(timeoutId);
  }, [notice]);

  return [notice, (text) => setNotice(text ? { text } : null)];
}

export function BottomNavigation({ current, notice, onNavigate, onUnavailable }) {
  function handleSelect(id, unavailableNotice) {
    onUnavailable(unavailableNotice);
    if (!unavailableNotice) onNavigate({ name: id });
  }

  return (
    <>
      <div className="hd-notice" role="status">{notice && <p>{notice.text}</p>}</div>
      <nav className="hd-nav" aria-label="Main">
        <ul>
          {NAV_ITEMS.map(({ id, label, notice: unavailableNotice, icon }) => (
            <li key={id}>
              <button type="button" aria-current={id === current ? 'page' : undefined} onClick={() => handleSelect(id, unavailableNotice)}>
                <svg viewBox="0 0 24 24" aria-hidden="true" focusable="false"><path d={icon} /></svg>
                <span>{label}</span>
              </button>
            </li>
          ))}
        </ul>
      </nav>
    </>
  );
}

/**
 * user: the session user ({ id, sub, email, name, picture }), or null in the dev preview.
 * preferences: answers from the saved onboarding profile. They are only all
 * missing in the dev preview, where the sample defaults apply.
 * onNavigate: opens another view, such as { name: 'explore', category: 'yoga' }.
 * unfinishedWorkout / completedWorkouts: nothing supplies these yet, so the
 * dashboard shows its first-time state.
 */
export default function HomeDashboard({ brand, user = null, preferences = {}, onNavigate, completedWorkouts = [] }) {
  const [notice, showNotice] = useNotice();
  const [unfinishedWorkout, setUnfinishedWorkout] = useState(null);
  const today = new Date();
  const week = buildWeek(preferences, today);
  const duration = preferences.workoutDuration ?? PREVIEW_DATA.durationMinutes;
  const isPersonalized = Boolean(preferences.workoutPreference || preferences.workoutDuration || preferences.weeklyAvailability);

  // Home stays usable without this card, so a failure here is not reported;
  // signing in and eligibility are handled where workouts are opened.
  useEffect(() => {
    const controller = new AbortController();
    fetchActiveSession(controller.signal).then(setUnfinishedWorkout, () => {});
    return () => controller.abort();
  }, []);

  // Onboarding review can be scrolled down when it hands over to this page.
  useEffect(() => {
    window.scrollTo(0, 0);
  }, []);

  return (
    <div className="home-dashboard">
      <main className="hd-content">
        <WelcomeHeader brand={brand} user={user} today={today} />
        {unfinishedWorkout && <ContinueWorkout workout={unfinishedWorkout} onContinue={() => onNavigate({ name: 'session', id: unfinishedWorkout.id })} />}
        <TodaysWorkoutCard category={week[0].category} duration={duration} onBrowse={() => onNavigate({ name: 'explore', category: week[0].category ?? undefined })} />
        <ExploreWorkoutCards onExplore={(category) => onNavigate({ name: 'explore', category })} />
        <WeeklyPlan week={week} duration={duration} isPersonalized={isPersonalized} hasAvailability={Boolean(preferences.weeklyAvailability)} />
        <WeeklyActivity completedWorkouts={completedWorkouts} />
      </main>
      <BottomNavigation current="home" notice={notice} onNavigate={onNavigate} onUnavailable={showNotice} />
    </div>
  );
}
