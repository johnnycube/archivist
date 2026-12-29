import { describe, expect, it } from 'vitest';
import { describeClient } from './client.js';

describe('describeClient', () => {
  it('names browser and system', () => {
    const cases = {
      'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0': 'Firefox on Linux',
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36':
        'Chrome on Windows',
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0':
        'Edge on Windows',
      'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15':
        'Safari on macOS',
      'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1':
        'Safari on iOS',
      'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36':
        'Chrome on Android',
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 OPR/120.0.0.0':
        'Opera on Windows'
    };
    for (const [ua, want] of Object.entries(cases)) expect(describeClient(ua)).toBe(want);
  });

  it('falls back to what it has', () => {
    expect(describeClient('curl/8.9.0')).toBe('curl');
    expect(describeClient('Something (Windows NT 10.0)')).toBe('Windows');
    expect(describeClient('my-script')).toBe('my-script');
    expect(describeClient('x'.repeat(60))).toBe('x'.repeat(40) + '…');
  });

  it('says so when there is nothing', () => {
    for (const ua of ['', '   ', null, undefined, 42]) {
      expect(describeClient(ua)).toBe('Unknown device');
    }
  });
});
