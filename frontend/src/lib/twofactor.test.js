import { describe, expect, it } from 'vitest';
import { cleanCode, groupSecret, qrPath, recoveryFile } from './twofactor.js';

const uri =
  'otpauth://totp/Archivist:me@example.com?algorithm=SHA1&digits=6&issuer=Archivist&period=30&secret=ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';

describe('qrPath', () => {
  it('draws the code as closed rectangles inside its own size', () => {
    const { size, d } = qrPath(uri);
    expect(size).toBeGreaterThan(21 + 8); // more than the smallest code plus its quiet zone
    const rects = [...d.matchAll(/M(\d+) (\d+)h(\d+)v1h-(\d+)z/g)];
    expect(rects.length).toBeGreaterThan(50);
    expect(rects.map((r) => r[0]).join('')).toBe(d); // nothing but rectangles
    for (const [, x, y, w, back] of rects) {
      expect(w).toBe(back);
      expect(Number(x)).toBeGreaterThanOrEqual(4); // the quiet zone stays empty
      expect(Number(y)).toBeGreaterThanOrEqual(4);
      expect(Number(x) + Number(w)).toBeLessThanOrEqual(size - 4);
      expect(Number(y)).toBeLessThan(size - 4);
    }
  });

  it('has the finder pattern in the corner and depends on the text', () => {
    const { d } = qrPath(uri);
    expect(d.startsWith('M4 4h7v1h-7z')).toBe(true); // top edge of the top-left finder
    expect(qrPath(uri + 'X').d).not.toBe(d);
    expect(qrPath(uri).d).toBe(d);
  });
});

describe('groupSecret', () => {
  it('groups by four and survives odd input', () => {
    expect(groupSecret('ABCDEFGHIJ')).toBe('ABCD EFGH IJ');
    expect(groupSecret('ABCD EFGH')).toBe('ABCD EFGH');
    expect(groupSecret('')).toBe('');
    expect(groupSecret(undefined)).toBe('');
  });
});

describe('recoveryFile', () => {
  it('lists the codes one per line under what they are', () => {
    const text = recoveryFile(
      ['aaaaa-bbbbb', 'ccccc-ddddd'],
      'me@example.com',
      new Date('2026-03-01T12:00:00Z')
    );
    const lines = text.split('\n');
    expect(lines[0]).toBe('Archivist recovery codes for me@example.com');
    expect(lines[1]).toBe('Created 2026-03-01');
    expect(lines.slice(-3)).toEqual(['aaaaa-bbbbb', 'ccccc-ddddd', '']);
  });

  it('works without an email or codes', () => {
    expect(recoveryFile(null, '').split('\n')[0]).toBe('Archivist recovery codes');
  });
});

describe('cleanCode', () => {
  it('strips the spaces of an authenticator code and leaves a recovery code', () => {
    expect(cleanCode(' 123 456 ')).toBe('123456');
    expect(cleanCode(' abcde-fghij ')).toBe('abcde-fghij');
    expect(cleanCode('ABCDE FGHIJ')).toBe('ABCDE FGHIJ');
    expect(cleanCode('')).toBe('');
    expect(cleanCode(null)).toBe('');
  });
});
