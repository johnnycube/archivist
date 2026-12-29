// Passkeys in the browser: turning the server's WebAuthn options (JSON, binary
// fields as base64url) into what navigator.credentials takes, and its answer
// back into JSON. Browsers do both themselves by now
// (PublicKeyCredential.parseCreationOptionsFromJSON, credential.toJSON); the
// conversions here are the same thing for the ones that do not.

// passkeysSupported(win) says whether this browser can use passkeys at all.
export function passkeysSupported(win = globalThis) {
  return !!(win && win.PublicKeyCredential && win.navigator && win.navigator.credentials);
}

// fromBase64url(s) decodes base64url (with or without padding) to bytes.
export function fromBase64url(s) {
  const b64 = String(s).replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

// toBase64url(buf) encodes an ArrayBuffer or typed array as unpadded base64url.
export function toBase64url(buf) {
  const bytes =
    buf instanceof ArrayBuffer
      ? new Uint8Array(buf)
      : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength);
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

const descriptors = (list) => (list || []).map((c) => ({ ...c, id: fromBase64url(c.id) }));

// creationOptions(json) is the `publicKey` for navigator.credentials.create.
export function creationOptions(json, PKC = globalThis.PublicKeyCredential) {
  if (PKC && typeof PKC.parseCreationOptionsFromJSON === 'function')
    return PKC.parseCreationOptionsFromJSON(json);
  return {
    ...json,
    challenge: fromBase64url(json.challenge),
    user: { ...json.user, id: fromBase64url(json.user.id) },
    excludeCredentials: descriptors(json.excludeCredentials)
  };
}

// requestOptions(json) is the `publicKey` for navigator.credentials.get.
export function requestOptions(json, PKC = globalThis.PublicKeyCredential) {
  if (PKC && typeof PKC.parseRequestOptionsFromJSON === 'function')
    return PKC.parseRequestOptionsFromJSON(json);
  return {
    ...json,
    challenge: fromBase64url(json.challenge),
    allowCredentials: descriptors(json.allowCredentials)
  };
}

// credentialJSON(cred) is a PublicKeyCredential as the server reads it.
export function credentialJSON(cred) {
  if (typeof cred.toJSON === 'function') return cred.toJSON();
  const r = cred.response;
  const response = { clientDataJSON: toBase64url(r.clientDataJSON) };
  if (r.attestationObject) {
    response.attestationObject = toBase64url(r.attestationObject);
    if (typeof r.getTransports === 'function') response.transports = r.getTransports();
  } else {
    response.authenticatorData = toBase64url(r.authenticatorData);
    response.signature = toBase64url(r.signature);
    if (r.userHandle) response.userHandle = toBase64url(r.userHandle);
  }
  return {
    id: cred.id,
    rawId: toBase64url(cred.rawId),
    type: cred.type,
    authenticatorAttachment: cred.authenticatorAttachment || undefined,
    response,
    clientExtensionResults:
      typeof cred.getClientExtensionResults === 'function' ? cred.getClientExtensionResults() : {}
  };
}

// createPasskey(options) asks the browser to make a passkey for the server's
// creation options ({publicKey}) and returns its answer as JSON.
export async function createPasskey(options, win = globalThis) {
  const cred = await win.navigator.credentials.create({
    publicKey: creationOptions(options.publicKey, win.PublicKeyCredential)
  });
  return credentialJSON(cred);
}

// getPasskey(options) asks the browser for a passkey of this server.
export async function getPasskey(options, win = globalThis) {
  const cred = await win.navigator.credentials.get({
    publicKey: requestOptions(options.publicKey, win.PublicKeyCredential)
  });
  return credentialJSON(cred);
}

// passkeyError(e) says what went wrong in words for the person at the
// screen. The browser's own errors say little on purpose (it does not tell a
// page whether the user cancelled or has no passkey); the server's messages
// are passed on.
export function passkeyError(e) {
  switch (e && e.name) {
    case 'NotAllowedError':
    case 'AbortError':
      return 'Nothing was chosen: the request was cancelled or timed out.';
    case 'InvalidStateError':
      return 'This device already holds a passkey for this account.';
    case 'SecurityError':
      return 'Passkeys do not work at this address. They need the address the server was set up for, over https.';
    case 'NotSupportedError':
      return 'This device cannot make the kind of passkey the server asks for.';
    default:
      return (e && e.message) || 'The passkey could not be used.';
  }
}
