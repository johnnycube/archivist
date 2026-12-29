// The timeline's conversation filter: `thread=<event id>` shows the
// conversation that event is part of (the events of its connection with its
// thread id). The server resolves it; the client only ever names an event.

const EVENT_ID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

// threadParam(value) is the event id a `thread` parameter may carry, in the
// form the server compares — or '' for anything that is not an id, which the
// server would answer with a 400.
export function threadParam(value) {
  const v = typeof value === 'string' ? value.trim() : '';
  return EVENT_ID.test(v) ? v.toLowerCase() : '';
}

// hasThread(event): the event is part of a conversation that can be shown.
export function hasThread(event) {
  return !!(
    event &&
    event.id &&
    typeof event.thread_external_id === 'string' &&
    event.thread_external_id
  );
}

// threadName(event) is what to call the conversation of an event: its thread
// id as the source wrote it, without a leading "kind:" (chat:Book Club) and
// cut to a line. Ids that are only a number or a hash say nothing, so they
// are not shown.
export function threadName(event) {
  if (!hasThread(event)) return '';
  let name = event.thread_external_id.trim().replace(/^[a-z][a-z0-9_-]{0,15}:\s*/i, '');
  if (!name || /^[0-9a-f_-]{8,}$/i.test(name) || /^\d+$/.test(name)) return '';
  if (name.length > 60) name = name.slice(0, 59).trimEnd() + '…';
  return name;
}
