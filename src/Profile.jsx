import { WorkoutPage } from './WorkoutExplore.jsx';

/** Shows who is signed in and lets them log out. */
export default function Profile({ brand, user, onNavigate, onLogout, isLoggingOut, logoutError }) {
  return (
    <WorkoutPage brand={brand} title="Profile" current="profile" onNavigate={onNavigate}>
      <section className="hd-card wk-message" aria-labelledby="wk-account-title">
        <h2 id="wk-account-title">Signed in</h2>
        {user?.name && <p>{user.name}</p>}
        {user?.email && <p style={{ overflowWrap: 'anywhere' }}>{user.email}</p>}
        <button className="logout-button" type="button" disabled={isLoggingOut} onClick={onLogout}>
          {isLoggingOut ? 'Logging out…' : 'Log out'}
        </button>
        {logoutError && <p className="prototype-note" role="alert">{logoutError}</p>}
      </section>
    </WorkoutPage>
  );
}
