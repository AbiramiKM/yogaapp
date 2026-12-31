import StartWorkout from './StartWorkout.jsx';
import { EQUIPMENT_OPTIONS } from './utils/equipment.js';
import { ViewLink, WorkoutFacts, WorkoutPage, WorkoutRequestState, getCategoryLabel } from './WorkoutExplore.jsx';
import { fetchWorkout, useWorkoutRequest } from './workoutApi.js';

function plural(count, word) {
  return `${count} ${word}${count === 1 ? '' : 's'}`;
}

function getPrescription({ durationSeconds, repetitions, sets, restSeconds }) {
  const target = durationSeconds ? plural(durationSeconds, 'second') : plural(repetitions, 'repetition');
  const rest = restSeconds ? `, ${plural(restSeconds, 'second')} rest` : '';
  return `${plural(sets, 'set')} of ${target}${rest}`;
}

function getEquipmentLabels(equipment) {
  return equipment.map((id) => EQUIPMENT_OPTIONS.find((option) => option.id === id)?.label ?? id).join(', ');
}

function Guidance({ title, children }) {
  if (!children) return null;
  return (
    <div className="wk-guidance">
      <h4>{title}</h4>
      <p>{children}</p>
    </div>
  );
}

export function Exercise({ exercise }) {
  const heading = <h3><span className="wk-position">{exercise.position}.</span> {exercise.name}</h3>;
  if (exercise.status !== 'available') {
    return (
      <li className="hd-card wk-exercise">
        {heading}
        <p className="wk-withdrawn">This exercise has been withdrawn, so its instructions and video aren’t shown.</p>
      </li>
    );
  }
  return (
    <li className="hd-card wk-exercise">
      {heading}
      <p className="wk-prescription">{getPrescription(exercise)}</p>
      {exercise.purpose && <p>{exercise.purpose}</p>}
      <p className="wk-video">
        {exercise.video?.status === 'withdrawn'
          ? 'The demonstration video has been withdrawn. You can still follow the written guidance.'
          : 'A demonstration video isn’t available yet. Follow the written guidance.'}
      </p>
      {exercise.instructions?.length > 0 && (
        <div className="wk-guidance">
          <h4>Instructions</h4>
          <ol>{exercise.instructions.map((step, index) => <li key={index}>{step}</li>)}</ol>
        </div>
      )}
      <Guidance title="Breathing">{exercise.breathingGuidance}</Guidance>
      <Guidance title="Common mistakes">{exercise.commonMistakes}</Guidance>
      <Guidance title="Easier option">{exercise.easierModification}</Guidance>
      <Guidance title="Equipment">{exercise.equipment && getEquipmentLabels(exercise.equipment)}</Guidance>
      {exercise.safetyNote && (
        <div className="wk-guidance wk-safety">
          <h4>Safety</h4>
          <p>{exercise.safetyNote}</p>
        </div>
      )}
    </li>
  );
}

export default function WorkoutDetail({ brand, id, onNavigate, onAccessProblem }) {
  const request = useWorkoutRequest(fetchWorkout, id, onAccessProblem);
  const workout = request.data;

  if (!workout) {
    return (
      <WorkoutPage brand={brand} title="Workout" onNavigate={onNavigate}>
        <WorkoutRequestState request={request} loadingText="Loading workout…" onNavigate={onNavigate} />
      </WorkoutPage>
    );
  }
  return (
    <WorkoutPage brand={brand} title={workout.title} onNavigate={onNavigate}>
      <section className="wk-summary" aria-label="About this workout">
        <ViewLink className="wk-back" view={{ name: 'explore', category: workout.category }} onNavigate={onNavigate}>
          All {getCategoryLabel(workout.category).toLowerCase()} workouts
        </ViewLink>
        <p>{workout.description}</p>
        <WorkoutFacts workout={workout} />
        {!workout.canStart && <p className="wk-unavailable">Currently unavailable to start, because some of its content has been withdrawn.</p>}
        {workout.canStart && <StartWorkout workoutVersionId={workout.workoutVersionId} onNavigate={onNavigate} onProblem={request.setProblem} />}
      </section>
      <section aria-labelledby="wk-exercises-title">
        <h2 id="wk-exercises-title">Exercises</h2>
        <ol className="wk-exercises">
          {workout.exercises.map((exercise) => <Exercise exercise={exercise} key={exercise.position} />)}
        </ol>
      </section>
    </WorkoutPage>
  );
}
