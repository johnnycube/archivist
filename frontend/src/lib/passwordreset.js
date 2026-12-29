// Helpers of the password reset by email: the link in the mail is
// /reset-password#token=<token>. The token is in the fragment so that the
// browser sends it to no server until the form is submitted.

// resetToken(hash) is the token in a location.hash, '' when there is none
// or it is not one: tokens are base32 text (A–Z, 2–7).
export function resetToken(hash) {
  const m = /^#token=([A-Z2-7]{16,64})$/.exec(String(hash || ''));
  return m ? m[1] : '';
}

// passwordProblem(password, repeat) is what keeps the form from being sent,
// '' when nothing does. The server has the last word on the password itself.
export function passwordProblem(password, repeat) {
  if (!password) return 'Enter a new password.';
  if (password.length < 8) return 'A password has at least 8 characters.';
  if (password !== repeat) return 'The two passwords are not the same.';
  return '';
}
