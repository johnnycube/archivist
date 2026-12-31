import { describe, expect, it } from 'vitest';
import { EXPORT_GUIDES } from './exportGuides.js';
import { richParts } from './richtext.js';

const short = (text) => richParts(text).map((p) => `${p.kind}:${p.text}`);

describe('richParts', () => {
  it('finds what is set apart', () => {
    expect(short('Set `MAX_UPLOAD_MB` to **8 GiB**, for *all* of [the parts].')).toEqual([
      'text:Set ',
      'code:MAX_UPLOAD_MB',
      'text: to ',
      'strong:8 GiB',
      'text:, for ',
      'em:all',
      'text: of ',
      'link:the parts',
      'text:.'
    ]);
  });
  it('takes nothing inside code for a mark, and keeps HTML as text', () => {
    expect(short('`a *b* [c]`')).toEqual(['code:a *b* [c]']);
    expect(short('<b>x</b>')).toEqual(['text:<b>x</b>']);
  });
  it('leaves a mark alone that is not closed', () => {
    expect(short('2 * 3 and `x')).toEqual(['text:2 * 3 and `x']);
    expect(richParts('')).toEqual([]);
    expect(richParts(undefined)).toEqual([]);
    expect(short(5)).toEqual(['text:5']);
  });
  it('finds only code in the export guides, as they are written', () => {
    const texts = EXPORT_GUIDES.flatMap((g) => [
      g.where,
      g.delivery,
      ...g.steps.flatMap((s) => s.items),
      ...g.choose,
      ...g.upload
    ]);
    const kinds = new Set(texts.flatMap(richParts).map((p) => p.kind));
    expect([...kinds].sort()).toEqual(['code', 'text']);
  });
});
