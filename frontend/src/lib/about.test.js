import { beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';

vi.mock('#lib/api.js', () => ({ api: { about: vi.fn() }, onSignedOut: vi.fn() }));

const HASH = '2220aa1f00000000000000000000000000000000';

let about, api, signOut;
beforeEach(async () => {
  vi.resetModules();
  const mocked = await import('#lib/api.js');
  api = mocked.api;
  api.about.mockReset();
  mocked.onSignedOut.mockReset();
  about = await import('./about.js');
  [[signOut]] = mocked.onSignedOut.mock.calls;
});

describe('loadBuild', () => {
  it('asks once', async () => {
    api.about.mockResolvedValue({ version: '1.2.3' });
    await Promise.all([about.loadBuild(), about.loadBuild()]);
    await about.loadBuild();
    expect(api.about).toHaveBeenCalledTimes(1);
    expect(get(about.build)).toEqual({ info: { version: '1.2.3' }, error: '' });
  });

  it('says what failed, and asks again the next time', async () => {
    api.about.mockRejectedValueOnce(new Error('HTTP 502'));
    await about.loadBuild();
    expect(get(about.build)).toEqual({ info: null, error: 'HTTP 502' });
    api.about.mockResolvedValue({ version: '1.2.3' });
    await about.loadBuild();
    expect(get(about.build)).toEqual({ info: { version: '1.2.3' }, error: '' });
  });

  it('forgets it when the user logs out, and asks again after the next login', async () => {
    api.about.mockResolvedValueOnce({ version: '1.2.3' });
    await about.loadBuild();
    signOut();
    expect(get(about.build)).toEqual({ info: null, error: '' });
    api.about.mockResolvedValueOnce({ version: '1.3.0' });
    await about.loadBuild();
    expect(get(about.build).info).toEqual({ version: '1.3.0' });
  });

  it.each(['resolve', 'reject'])(
    'drops an answer (%s) that comes after the logout',
    async (how) => {
      const late = Promise.withResolvers();
      api.about.mockReturnValueOnce(late.promise);
      const first = about.loadBuild();
      signOut();
      api.about.mockResolvedValueOnce({ version: 'new' });
      const second = about.loadBuild();
      late[how](how === 'resolve' ? { version: 'old' } : new Error('old'));
      await Promise.all([first, second]);
      expect(get(about.build)).toEqual({ info: { version: 'new' }, error: '' });
      await about.loadBuild();
      expect(api.about).toHaveBeenCalledTimes(2);
    }
  );
});

it('links full commit hashes only', () => {
  expect(about.commitUrl(HASH)).toBe(`${about.REPOSITORY}/commit/${HASH}`);
  for (const c of [undefined, '', '2220aa1', HASH + '/..', HASH.toUpperCase()])
    expect(about.commitUrl(c)).toBe('');
});
