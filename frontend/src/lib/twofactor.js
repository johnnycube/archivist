// Helpers of the two-factor card on the account page: the QR code an
// authenticator app scans, and the forms a secret and the recovery codes are
// shown and saved in.
import { m } from '#lib/paraglide/messages.js';
import { encode } from 'uqr';

// qrPath(text) is the QR code of text as one SVG path: {size, d}, for a
// viewBox of "0 0 size size" (a module is one unit; the quiet zone of four
// modules the standard asks for is included). Drawn by the page itself, so
// the secret in an otpauth:// URI goes to no image service.
export function qrPath(text) {
  const { size, data } = encode(String(text), { ecc: 'M', border: 4 });
  let d = '';
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      if (!data[y][x]) continue;
      // Runs of dark modules in a row become one rectangle.
      let w = 1;
      while (x + w < size && data[y][x + w]) w++;
      d += `M${x} ${y}h${w}v1h-${w}z`;
      x += w - 1;
    }
  }
  return { size, d };
}

// groupSecret('ABCDEFGH…') is 'ABCD EFGH …': a base32 secret as people type
// it into an authenticator app that cannot scan.
export function groupSecret(secret) {
  return (
    String(secret || '')
      .replace(/\s+/g, '')
      .match(/.{1,4}/g) || []
  ).join(' ');
}

// recoveryFile(codes, email, at) is the text of the file the page offers for
// download: what the codes are for, then one per line.
export function recoveryFile(codes, email, at = new Date()) {
  return [
    email ? m.recovery_file_title_for({ email }) : m.recovery_file_title(),
    m.recovery_file_created({ date: at.toISOString().slice(0, 10) }),
    '',
    m.recovery_file_use(),
    m.recovery_file_keep(),
    '',
    ...(codes || []),
    ''
  ].join('\n');
}

// cleanCode is what is sent for a code as typed: an authenticator code
// without its spaces, a recovery code as it is (the server takes upper case,
// spaces and a missing dash).
export function cleanCode(typed) {
  const s = String(typed || '').trim();
  const digits = s.replace(/\s+/g, '');
  return /^\d+$/.test(digits) ? digits : s;
}
