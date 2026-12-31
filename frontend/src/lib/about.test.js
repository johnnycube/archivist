import { beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';

vi.mock('#lib/api.js', () => ({ api: { about: vi.fn() } }));

const HASH = '2220aa1f00000000000000000000000000000000';

let about, api;
beforeEach(async () => {
  vi.resetModules();
  ({ api } = await import('#lib/api.js'));
  api.about.mockReset();
  about = await import('./about.js');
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
});

it('links full commit hashes only', () => {
  expect(about.commitUrl(HASH)).toBe(`${about.REPOSITORY}/commit/${HASH}`);
  for (const c of [undefined, '', '2220aa1', HASH + '/..', HASH.toUpperCase()])
    expect(about.commitUrl(c)).toBe('');
});

it('shortens a hash in a version', () => {
  expect(about.shortVersion('0.2.0')).toBe('0.2.0');
  expect(about.shortVersion(HASH)).toBe('2220aa1f0000');
  expect(about.shortVersion(undefined)).toBe('');
});
