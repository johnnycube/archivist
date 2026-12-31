import { describe, expect, it, vi } from 'vitest';
import {
  createPasskey,
  creationOptions,
  credentialJSON,
  fromBase64url,
  getPasskey,
  passkeyError,
  passkeysSupported,
  requestOptions,
  toBase64url
} from './passkeys.js';

const bytes = (...b) => new Uint8Array(b);

describe('base64url', () => {
  it('round-trips bytes without padding and with the URL alphabet', () => {
    const all = bytes(0xfb, 0xff, 0xfe, 0, 1);
    expect(toBase64url(all)).toBe('-__-AAE');
    expect([...fromBase64url('-__-AAE')]).toEqual([...all]);
    expect([...fromBase64url('-__-AAE=')]).toEqual([...all]);
    expect(toBase64url(all.buffer)).toBe('-__-AAE');
    expect(toBase64url(bytes())).toBe('');
  });

  it('encodes a view of a larger buffer as the view only', () => {
    const big = bytes(9, 9, 1, 2, 3, 9);
    expect(toBase64url(new Uint8Array(big.buffer, 2, 3))).toBe(toBase64url(bytes(1, 2, 3)));
  });
});

describe('passkeysSupported', () => {
  it('needs PublicKeyCredential and navigator.credentials', () => {
    expect(passkeysSupported({ PublicKeyCredential: {}, navigator: { credentials: {} } })).toBe(
      true
    );
    expect(passkeysSupported({ navigator: { credentials: {} } })).toBe(false);
    expect(passkeysSupported({ PublicKeyCredential: {}, navigator: {} })).toBe(false);
    expect(passkeysSupported(null)).toBe(false);
  });
});

const creation = {
  challenge: 'AQID',
  rp: { id: 'archive.example.com', name: 'Archivist' },
  user: { id: 'BAUG', name: 'me@example.com', displayName: 'me@example.com' },
  excludeCredentials: [{ type: 'public-key', id: 'BwgJ' }]
};

describe('creationOptions and requestOptions', () => {
  it('use the browser where it can', () => {
    const PKC = {
      parseCreationOptionsFromJSON: vi.fn(() => 'created'),
      parseRequestOptionsFromJSON: vi.fn(() => 'requested')
    };
    expect(creationOptions(creation, PKC)).toBe('created');
    expect(requestOptions({ challenge: 'AQID' }, PKC)).toBe('requested');
    expect(PKC.parseCreationOptionsFromJSON).toHaveBeenCalledWith(creation);
  });

  it('decode the binary fields themselves where it cannot', () => {
    const c = creationOptions(creation, {});
    expect([...c.challenge]).toEqual([1, 2, 3]);
    expect([...c.user.id]).toEqual([4, 5, 6]);
    expect(c.user.name).toBe('me@example.com');
    expect([...c.excludeCredentials[0].id]).toEqual([7, 8, 9]);
    expect(c.rp).toEqual(creation.rp);

    const r = requestOptions({ challenge: 'AQID', rpId: 'archive.example.com' }, undefined);
    expect([...r.challenge]).toEqual([1, 2, 3]);
    expect(r.allowCredentials).toEqual([]);
    expect(r.rpId).toBe('archive.example.com');
  });
});

describe('credentialJSON', () => {
  it('uses toJSON where the browser has it', () => {
    expect(credentialJSON({ toJSON: () => ({ id: 'x' }) })).toEqual({ id: 'x' });
  });

  it('encodes a new credential', () => {
    const got = credentialJSON({
      id: 'AQI',
      rawId: bytes(1, 2).buffer,
      type: 'public-key',
      authenticatorAttachment: 'platform',
      response: {
        clientDataJSON: bytes(3).buffer,
        attestationObject: bytes(4).buffer,
        getTransports: () => ['internal']
      },
      getClientExtensionResults: () => ({ credProps: { rk: true } })
    });
    expect(got).toEqual({
      id: 'AQI',
      rawId: 'AQI',
      type: 'public-key',
      authenticatorAttachment: 'platform',
      response: { clientDataJSON: 'Aw', attestationObject: 'BA', transports: ['internal'] },
      clientExtensionResults: { credProps: { rk: true } }
    });
  });

  it('encodes an assertion, with and without a user handle', () => {
    const cred = {
      id: 'AQI',
      rawId: bytes(1, 2).buffer,
      type: 'public-key',
      response: {
        clientDataJSON: bytes(3).buffer,
        authenticatorData: bytes(5).buffer,
        signature: bytes(6).buffer,
        userHandle: bytes(7).buffer
      }
    };
    expect(credentialJSON(cred).response).toEqual({
      clientDataJSON: 'Aw',
      authenticatorData: 'BQ',
      signature: 'Bg',
      userHandle: 'Bw'
    });
    expect(credentialJSON(cred).clientExtensionResults).toEqual({});
    cred.response.userHandle = null;
    expect(credentialJSON(cred).response.userHandle).toBeUndefined();
  });
});

describe('createPasskey and getPasskey', () => {
  it('hand the options to the browser and return its answer as JSON', async () => {
    const win = {
      PublicKeyCredential: {
        parseCreationOptionsFromJSON: (j) => ({ parsed: j }),
        parseRequestOptionsFromJSON: (j) => ({ parsed: j })
      },
      navigator: {
        credentials: {
          create: vi.fn(async () => ({ toJSON: () => ({ id: 'made' }) })),
          get: vi.fn(async () => ({ toJSON: () => ({ id: 'got' }) }))
        }
      }
    };
    expect(await createPasskey({ publicKey: creation }, win)).toEqual({ id: 'made' });
    expect(win.navigator.credentials.create).toHaveBeenCalledWith({
      publicKey: { parsed: creation }
    });
    expect(await getPasskey({ publicKey: { challenge: 'AQID' } }, win)).toEqual({ id: 'got' });
    expect(win.navigator.credentials.get).toHaveBeenCalledWith({
      publicKey: { parsed: { challenge: 'AQID' } }
    });
  });
});

describe('passkeyError', () => {
  it('names what the browser reports', () => {
    expect(passkeyError({ name: 'NotAllowedError', message: 'x' })).toMatch(
      /cancelled or timed out/
    );
    expect(passkeyError({ name: 'AbortError' })).toMatch(/cancelled/);
    expect(passkeyError({ name: 'InvalidStateError' })).toMatch(/already holds/);
    expect(passkeyError({ name: 'SecurityError' })).toMatch(/https/);
    expect(passkeyError({ name: 'NotSupportedError' })).toMatch(/cannot make/);
  });

  it('passes the server’s message on', () => {
    expect(passkeyError(new Error('this passkey is not known here'))).toBe(
      'this passkey is not known here'
    );
    expect(passkeyError(null)).toBe('The passkey could not be used.');
    expect(passkeyError({})).toBe('The passkey could not be used.');
  });
});
