// The account's audit log in words (GET /api/auth/activity). The server sends
// a fixed set of action names; one this page does not know yet (a newer
// server) is shown as it is rather than hidden.
import { m } from '#lib/paraglide/messages.js';
const ACTIONS = {
  signed_up: () => m.activity_signed_up(),
  logged_in: () => m.activity_logged_in(),
  logged_in_provider: (provider) =>
    provider
      ? m.activity_logged_in_provider({ provider })
      : m.activity_logged_in_provider_unnamed(),
  password_changed: () => m.activity_password_changed(),
  password_reset: () => m.activity_password_reset(),
  password_reset_email: () => m.activity_password_reset_email(),
  login_linked: (provider) =>
    provider ? m.activity_login_linked({ provider }) : m.activity_login_linked_unnamed(),
  login_unlinked: (provider) =>
    provider ? m.activity_login_unlinked({ provider }) : m.activity_login_unlinked_unnamed(),
  logins_unlinked: () => m.activity_logins_unlinked(),
  session_revoked: () => m.activity_session_revoked(),
  other_sessions_revoked: () => m.activity_other_sessions_revoked(),
  logged_in_passkey: (name) =>
    name ? m.activity_logged_in_passkey_named({ name }) : m.activity_logged_in_passkey(),
  passkey_added: (name) =>
    name ? m.activity_passkey_added_named({ name }) : m.activity_passkey_added(),
  passkey_removed: (name) =>
    name ? m.activity_passkey_removed_named({ name }) : m.activity_passkey_removed(),
  passkeys_removed: () => m.activity_passkeys_removed(),
  passkey_cloned: (name) =>
    name ? m.activity_passkey_cloned_named({ name }) : m.activity_passkey_cloned(),
  two_factor_enabled: () => m.activity_two_factor_enabled(),
  two_factor_disabled: () => m.activity_two_factor_disabled(),
  two_factor_reset: () => m.activity_two_factor_reset(),
  recovery_code_used: () => m.activity_recovery_code_used(),
  recovery_codes_replaced: () => m.activity_recovery_codes_replaced()
};

// describeActivity(entry, providers): providers is [{id, name}] as the server
// lists them; a provider that is no longer configured keeps its id.
export function describeActivity(entry, providers = []) {
  const action = entry && typeof entry.action === 'string' ? entry.action : '';
  // Own keys only: 'constructor' is not an action.
  if (!Object.hasOwn(ACTIONS, action)) return action || m.activity_unknown();
  const label = ACTIONS[action];
  const detail = typeof entry.detail === 'string' ? entry.detail : '';
  // A passkey's detail is the name its owner gave it, never a provider.
  if (action.includes('passkey')) return label(detail);
  const provider = providers.find((p) => p.id === detail);
  return label(provider ? provider.name : detail);
}
