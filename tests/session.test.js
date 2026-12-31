import assert from 'node:assert/strict';
import test from 'node:test';
import { createSessionControls, createStarter, MESSAGES } from '../src/session.js';
import { ApiError, getViewUrl, readView } from '../src/workoutApi.js';

const at = (revision, extra = {}) => ({ id: 's1', revision, status: 'in_progress', currentPosition: 1, stepCount: 3, ...extra });
const fails = (code, session) => async () => { throw new ApiError(code, session); };
const returns = (value) => async () => value;

// Calls the next scripted reply and records what was asked.
function scripted(...replies) {
  const calls = [];
  const next = async (...args) => { calls.push(args); return replies.shift()(); };
  return { calls, next };
}

function setup({ change = [], fetch = [] }) {
  const changes = scripted(...change);
  const fetches = scripted(...fetch);
  const seen = { sessions: [], messages: [], unsynced: [], problems: [], busy: [] };
  const controls = createSessionControls({
    api: { changeSession: changes.next, fetchSession: fetches.next },
    onSession: (s) => seen.sessions.push(s.revision),
    onMessage: (m) => { if (m) seen.messages.push(m); },
    onBusy: (b) => seen.busy.push(b),
    onUnsynced: (u) => seen.unsynced.push(u),
    onProblem: (p) => seen.problems.push(p),
  });
  return { controls, seen, changes, fetches };
}

test('a change sends the revision that was read and shows the result', async () => {
  const { controls, seen, changes } = setup({ change: [returns(at(5))] });
  await controls.change(at(4), 'advance');
  assert.deepEqual(changes.calls, [['s1', 'advance', 4]]);
  assert.deepEqual(seen, { sessions: [5], messages: [], unsynced: [], problems: [], busy: [true, false] });
});

test('a conflict shows the current session and says why', async () => {
  const { controls, seen, fetches } = setup({ change: [fails('revision_conflict', at(9))] });
  await controls.change(at(4), 'pause');
  assert.deepEqual(seen.sessions, [9]);
  assert.match(seen.messages[0], /updated somewhere else/);
  assert.equal(fetches.calls.length, 0);
});

for (const code of ['network', 'invalid_response', 'sessions_unavailable', 'eligibility_unavailable']) {
  test(`after ${code}, a saved change is recognised without sending it again`, async () => {
    const { controls, seen, changes } = setup({ change: [fails(code)], fetch: [returns(at(5))] });
    await controls.change(at(4), 'advance');
    assert.deepEqual(seen.sessions, [5]);
    assert.deepEqual(seen.messages, [MESSAGES.recovered]);
    assert.equal(changes.calls.length, 1);
  });
}

test('an unsaved change is reported so it can be tried again', async () => {
  const { controls, seen } = setup({ change: [fails('network')], fetch: [returns(at(4))] });
  await controls.change(at(4), 'advance');
  assert.deepEqual(seen.messages, [MESSAGES.notSaved]);
});

test('nothing can be changed until an unknown outcome is checked', async () => {
  const { controls, seen, changes } = setup({
    change: [fails('network')],
    fetch: [fails('network'), returns(at(5))],
  });
  await controls.change(at(4), 'advance');
  assert.deepEqual(seen.unsynced, [true]);
  await controls.change(at(4), 'advance');
  assert.equal(changes.calls.length, 1);
  await controls.recheck();
  assert.deepEqual(seen.unsynced, [true, false]);
  assert.deepEqual(seen.sessions, [5]);
});

for (const code of ['authentication_required', 'adults_only', 'adult_confirmation_required', 'session_not_found']) {
  test(`${code} is handed to the page`, async () => {
    const { controls, seen } = setup({ change: [fails(code)] });
    await controls.change(at(4), 'pause');
    assert.deepEqual(seen.problems, [code]);
  });
}

test('repeated presses send one request', async () => {
  let release;
  const { controls, changes } = setup({ change: [() => new Promise((resolve) => { release = resolve; })] });
  const first = controls.change(at(4), 'advance');
  await controls.change(at(4), 'advance');
  assert.equal(changes.calls.length, 1);
  release(at(5));
  await first;
});

function starter(...replies) {
  const items = new Map();
  const storage = { getItem: (k) => items.get(k) ?? null, setItem: (k, v) => items.set(k, v), removeItem: (k) => items.delete(k) };
  const calls = scripted(...replies);
  let n = 0;
  const make = () => createStarter({ storage, newId: () => `id${++n}`, api: { startSession: calls.next } });
  return { make, calls, items };
}

test('a retry after a lost connection reuses the request ID, also after a refresh', async () => {
  const { make, calls, items } = starter(fails('network'), returns(at(1)));
  assert.deepEqual(await make()('v1'), { message: MESSAGES.startFailed });
  assert.deepEqual(await make()('v1'), { session: at(1) });
  assert.deepEqual(calls.calls, [['v1', 'id1'], ['v1', 'id1']]);
  assert.equal(items.size, 0);
});

test('a kept ID that belongs to an ended session is replaced', async () => {
  const { make, calls } = starter(returns(at(3, { status: 'completed' })), returns(at(1)));
  assert.deepEqual(await make()('v1'), { session: at(1) });
  assert.deepEqual(calls.calls.map(([, id]) => id), ['id1', 'id2']);
});

test('an unfinished workout is offered instead of starting another', async () => {
  const { make, items } = starter(fails('active_session_exists', at(2)));
  assert.deepEqual(await make()('v1'), { active: at(2) });
  assert.equal(items.size, 0);
});

test('refusals are explained or handed to the page', async () => {
  assert.deepEqual(await starter(fails('workout_unavailable')).make()('v1'), { message: MESSAGES.unavailable });
  assert.deepEqual(await starter(fails('adults_only')).make()('v1'), { problem: 'adults_only' });
});

test('repeated Start presses send one request', async () => {
  let release;
  const { make, calls } = starter(() => new Promise((resolve) => { release = resolve; }));
  const start = make();
  const first = start('v1');
  assert.equal(await start('v1'), undefined);
  release(at(1));
  await first;
  assert.equal(calls.calls.length, 1);
});

test('the player address survives a refresh', () => {
  const url = getViewUrl({ name: 'session', id: 'abc' });
  assert.deepEqual(readView(url.slice(1)), { name: 'session', id: 'abc' });
});
