import { describe, expect, it } from 'vitest';
import { describeActivity } from './activity.js';

const providers = [{ id: 'idp', name: 'Example IdP' }];

describe('describeActivity', () => {
  it('puts every action the server records in words', () => {
    const cases = {
      signed_up: 'Account created',
      logged_in: 'Logged in with the password',
      password_changed: 'Password changed',
      password_reset: 'Password reset by the operator',
      logins_unlinked: 'Linked logins removed by the operator',
      session_revoked: 'Signed out a session',
      other_sessions_revoked: 'Signed out all other sessions',
      two_factor_enabled: 'Two-factor login switched on',
      two_factor_disabled: 'Two-factor login switched off',
      two_factor_reset: 'Two-factor login switched off by the operator',
      recovery_code_used: 'A recovery code was used to log in',
      recovery_codes_replaced: 'New recovery codes created'
    };
    for (const [action, want] of Object.entries(cases)) {
      expect(describeActivity({ action, detail: '' }, providers)).toBe(want);
    }
  });

  it('names the provider, by its id when it is no longer configured', () => {
    expect(describeActivity({ action: 'logged_in_provider', detail: 'idp' }, providers)).toBe(
      'Logged in through Example IdP'
    );
    expect(describeActivity({ action: 'login_linked', detail: 'gone' }, providers)).toBe(
      'Linked a login at gone'
    );
    expect(describeActivity({ action: 'login_unlinked', detail: '' })).toBe(
      'Removed a login at an identity provider'
    );
  });

  it('shows an action it does not know as it is', () => {
    expect(describeActivity({ action: 'something_new', detail: 'x' }, providers)).toBe(
      'something_new'
    );
    expect(describeActivity({}, providers)).toBe('Unknown activity');
    expect(describeActivity(null)).toBe('Unknown activity');
    expect(describeActivity({ action: 'constructor' })).toBe('constructor');
  });
});

describe('passkey entries', () => {
  it('show the passkey’s name, never a provider of the same name', () => {
    const providers = [{ id: 'gitea', name: 'Company Gitea' }];
    expect(describeActivity({ action: 'passkey_added', detail: 'gitea' }, providers)).toBe(
      'Passkey “gitea” added'
    );
    expect(describeActivity({ action: 'logged_in_passkey', detail: '' }, providers)).toBe(
      'Logged in with the passkey'
    );
    expect(describeActivity({ action: 'passkey_cloned', detail: 'Key' })).toMatch(/refused/);
    expect(describeActivity({ action: 'passkeys_removed' })).toMatch(/operator/);
    expect(describeActivity({ action: 'passkey_removed', detail: 'Key' })).toBe(
      'Passkey “Key” removed'
    );
  });
});
