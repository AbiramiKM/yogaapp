import { useState } from 'react';
import { confirmAdult } from './workoutApi.js';

// These answers replace the prompt instead of appearing inside it.
const HANDLED_BY_PAGE = ['authentication_required', 'profile_required', 'adults_only'];

/** Shown only when the API answers adult_confirmation_required. */
export default function AdultConfirmation({ onConfirmed, onRefused }) {
  const [isSaving, setIsSaving] = useState(false);
  const [error, setError] = useState('');

  async function handleConfirm() {
    setIsSaving(true);
    setError('');
    try {
      await confirmAdult();
    } catch ({ code }) {
      if (HANDLED_BY_PAGE.includes(code)) {
        onRefused(code);
        return;
      }
      setError('We couldn’t save your confirmation. Please try again.');
      setIsSaving(false);
      return;
    }
    onConfirmed();
  }

  return (
    <section className="hd-card wk-message" aria-labelledby="wk-adult-title">
      <h2 id="wk-adult-title">Are you 18 or older?</h2>
      <p>Workouts in daY²oga are for adults only. Please confirm your age to continue. We rely on your answer and don’t verify it.</p>
      <button className="hd-primary-button" type="button" disabled={isSaving} onClick={handleConfirm}>
        {isSaving ? 'Saving…' : 'I confirm I am 18 or older'}
      </button>
      <p className="wk-error" role="alert">{error}</p>
    </section>
  );
}
