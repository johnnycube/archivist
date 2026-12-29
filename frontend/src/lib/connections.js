// The timeline's connection filter. A connection is an account at a source
// that imports went into (GET /api/connections: [{id, source, label, events}]).

// connectionChoices(connections) are the connections worth offering as a
// filter: those of sources that have more than one. With one connection per
// source the source filter already says the same. A connection that is
// selected (ids in `selected`, a Set) is always offered, so that a filter
// from a link can be seen and taken off.
export function connectionChoices(connections, selected = new Set()) {
  const list = Array.isArray(connections) ? connections.filter((c) => c && c.id) : [];
  const perSource = new Map();
  for (const c of list) perSource.set(c.source, (perSource.get(c.source) || 0) + 1);
  return list.filter((c) => perSource.get(c.source) > 1 || selected.has(c.id));
}

// connectionName(c) is how a connection is shown: its label; the one made
// without a label is "default", as the import form calls it.
export function connectionName(c) {
  const label = c && typeof c.label === 'string' ? c.label.trim() : '';
  return label || 'default';
}

// knownConnections(ids, connections) keeps the ids that are connections of
// this account: a link made by somebody else carries ids that mean nothing
// here, and would only filter everything away.
export function knownConnections(ids, connections) {
  const known = new Set((Array.isArray(connections) ? connections : []).map((c) => c && c.id));
  return new Set([...ids].filter((id) => known.has(id)));
}
