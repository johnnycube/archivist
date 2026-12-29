// The account's audit log in words (GET /api/auth/activity). The server sends
// a fixed set of action names; one this page does not know yet (a newer
// server) is shown as it is rather than hidden.
const ACTIONS = {
  signed_up: () => 'Account created',
  logged_in: () => 'Logged in with the password',
  logged_in_provider: (p) => 'Logged in through ' + p,
  password_changed: () => 'Password changed',
  password_reset: () => 'Password reset by the operator',
  password_reset_email: () => 'Password reset through a link sent by email',
  login_linked: (p) => 'Linked a login at ' + p,
  login_unlinked: (p) => 'Removed a login at ' + p,
  logins_unlinked: () => 'Linked logins removed by the operator',
  session_revoked: () => 'Signed out a session',
  other_sessions_revoked: () => 'Signed out all other sessions',
  logged_in_passkey: (d) => 'Logged in with the passkey' + (d ? ' “' + d + '”' : ''),
  passkey_added: (d) => 'Passkey' + (d ? ' “' + d + '”' : '') + ' added',
  passkey_removed: (d) => 'Passkey' + (d ? ' “' + d + '”' : '') + ' removed',
  passkeys_removed: () => 'All passkeys removed by the operator',
  passkey_cloned: (d) =>
    'A login with the passkey' +
    (d ? ' “' + d + '”' : '') +
    ' was refused: a copy of it seems to be in use. Remove it.',
  two_factor_enabled: () => 'Two-factor login switched on',
  two_factor_disabled: () => 'Two-factor login switched off',
  two_factor_reset: () => 'Two-factor login switched off by the operator',
  recovery_code_used: () => 'A recovery code was used to log in',
  recovery_codes_replaced: () => 'New recovery codes created'
};

// describeActivity(entry, providers): providers is [{id, name}] as the server
// lists them; a provider that is no longer configured keeps its id.
export function describeActivity(entry, providers = []) {
  const action = entry && typeof entry.action === 'string' ? entry.action : '';
  // Own keys only: 'constructor' is not an action.
  if (!Object.hasOwn(ACTIONS, action)) return action || 'Unknown activity';
  const label = ACTIONS[action];
  const detail = typeof entry.detail === 'string' ? entry.detail : '';
  // A passkey's detail is the name its owner gave it, never a provider.
  if (action.includes('passkey')) return label(detail);
  const provider = providers.find((p) => p.id === detail);
  return label(provider ? provider.name : detail || 'an identity provider');
}
