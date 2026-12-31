import assert from 'node:assert/strict';
import test from 'node:test';
import { getViewUrl, readView } from '../src/workoutApi.js';

test('the Profile address survives a refresh', () => {
  const url = getViewUrl({ name: 'profile' });
  assert.equal(url, '/?view=profile');
  assert.deepEqual(readView(url.slice(1)), { name: 'profile' });
});
