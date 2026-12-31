import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { categoryName } from './categories.js';

describe('categoryName', () => {
  it('knows every category of the server', () => {
    const source = readFileSync('../internal/domain/event.go', 'utf8');
    const known = [...source.matchAll(/^\s+Category\w+\s+Category = "(\w+)"/gm)].map((f) => f[1]);
    expect(known.length).toBeGreaterThan(5);
    const page = readFileSync('src/lib/categories.js', 'utf8');
    for (const c of known) expect(page).toContain(`m.category_${c}()`);
    expect(known.map(categoryName)).toEqual(known); // in English
  });
  it('shows one it does not know as it is', () => {
    expect(categoryName('toString')).toBe('toString');
    expect(categoryName('new')).toBe('new');
  });
});
