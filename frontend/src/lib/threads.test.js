import { describe, expect, it } from 'vitest';
import { hasThread, threadName, threadParam } from './threads.js';

const ID = '3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b';

describe('threadParam', () => {
  it('keeps an event id, in lower case', () => {
    expect(threadParam(ID)).toBe(ID);
    expect(threadParam('  ' + ID.toUpperCase() + ' ')).toBe(ID);
  });
  it('drops everything else', () => {
    for (const v of ['', 'chat-a', ID + '0', ID.slice(1), "x' OR '1'='1", null, undefined, 7, [ID]])
      expect(threadParam(v)).toBe('');
  });
});

describe('hasThread', () => {
  it('needs an id and a thread id', () => {
    expect(hasThread({ id: ID, thread_external_id: 'chat:a' })).toBe(true);
    expect(hasThread({ id: ID, thread_external_id: '' })).toBe(false);
    expect(hasThread({ id: ID })).toBe(false);
    expect(hasThread({ thread_external_id: 'chat:a' })).toBe(false);
    expect(hasThread({ id: ID, thread_external_id: 5 })).toBe(false);
    expect(hasThread(null)).toBe(false);
  });
});

describe('threadName', () => {
  const name = (t) => threadName({ id: ID, thread_external_id: t });
  it('shows a readable thread id without its kind', () => {
    expect(name('chat:Book Club')).toBe('Book Club');
    expect(name('Book Club')).toBe('Book Club');
    expect(name('  dm: Ada  ')).toBe('Ada');
  });
  it('shows nothing for ids that say nothing', () => {
    expect(name('1234567890')).toBe('');
    expect(name('conv:9f8e7d6c5b4a')).toBe('');
    expect(name('3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b')).toBe('');
    expect(name('chat:')).toBe('');
    expect(threadName({ id: ID })).toBe('');
    expect(threadName(null)).toBe('');
  });
  it('cuts a long one to a line', () => {
    const long = name('chat:' + 'word '.repeat(40));
    expect(long.length).toBeLessThanOrEqual(60);
    expect(long.endsWith('…')).toBe(true);
  });
});
