import assert from 'node:assert/strict';
import test from 'node:test';
import { createLogout, LOGOUT_ERROR, requestLogout } from '../src/logout.js';

const reply = (status, body) => async () => new Response(body, { status });
const confirmed = reply(200, '{"ok":true}');
const offline = async () => { throw new TypeError('Failed to fetch'); };

// Records what the app would be told.
function setup(fetchImpl) {
  const events = [];
  const logout = createLogout({
    fetchImpl,
    onPending: (pending) => events.push(`pending ${pending}`),
    onError: (message) => events.push(`error ${message}`),
    onSuccess: () => events.push('signed out'),
  });
  return { events, logout };
}

const failed = ['error ', 'pending true', 'pending false', `error ${LOGOUT_ERROR}`];
const succeeded = ['error ', 'pending true', 'pending false', 'signed out'];

test('sends a same-origin POST', async () => {
  let sent;
  await requestLogout(async (url, options) => { sent = [url, options.method, options.credentials]; return confirmed(); });
  assert.deepEqual(sent, ['/api/auth/google/logout', 'POST', 'same-origin']);
});

test('signs out once the server confirms', async () => {
  const { events, logout } = setup(confirmed);
  await logout();
  assert.deepEqual(events, succeeded);
});

for (const [name, fetchImpl] of [
  ['the network fails', offline],
  ['the server refuses', reply(403, '{"code":"cross_origin_request"}')],
  ['the server errors', reply(500, 'Internal Server Error')],
  ['an error status says ok', reply(503, '{"ok":true}')],
  ['the reply is not JSON', reply(200, '<!doctype html>')],
  ['the reply does not say ok', reply(200, '{"ok":false}')],
  ['the reply is null', reply(200, 'null')],
]) {
  test(`stays signed in when ${name}`, async () => {
    const { events, logout } = setup(fetchImpl);
    await logout();
    assert.deepEqual(events, failed);
  });
}

test('can be retried after a failure', async () => {
  const replies = [offline, confirmed];
  const { events, logout } = setup((...args) => replies.shift()(...args));
  await logout();
  await logout();
  assert.deepEqual(events, [...failed, ...succeeded]);
});

test('ignores repeat presses while a request is in flight', async () => {
  let calls = 0;
  let answer;
  const { events, logout } = setup(() => { calls += 1; return new Promise((resolve) => { answer = resolve; }); });
  const first = logout();
  await logout();
  await logout();
  assert.equal(calls, 1);
  assert.deepEqual(events, ['error ', 'pending true']);
  answer(await confirmed());
  await first;
  assert.deepEqual(events, succeeded);
});
