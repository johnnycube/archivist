import { describe, expect, it } from 'vitest';
import { passwordProblem, resetToken } from './passwordreset.js';

// The shape of a token (26 characters of base32), not one.
const sample = 'AB27'.repeat(6) + 'CD';

describe('resetToken', () => {
  it('reads the token of a reset link', () => {
    expect(resetToken('#token=' + sample)).toBe(sample);
  });
  it('is empty for anything else', () => {
    for (const hash of [
      '',
      null,
      undefined,
      '#',
      '#token=',
      '#token=short',
      '#token=' + sample.toLowerCase(),
      '#token=' + sample + '&x=1',
      '#other=' + sample,
      '#token=' + sample + '<script>',
      '#token=' + 'A'.repeat(65)
    ]) {
      expect(resetToken(hash)).toBe('');
    }
  });
});

describe('passwordProblem', () => {
  it('names what is missing', () => {
    expect(passwordProblem('', '')).toMatch(/Enter/);
    expect(passwordProblem('short', 'short')).toMatch(/8 characters/);
    expect(passwordProblem('long-enough-1', 'long-enough-2')).toMatch(/not the same/);
  });
  it('is empty when the form can be sent', () => {
    expect(passwordProblem('long-enough-1', 'long-enough-1')).toBe('');
  });
});
