package app

// HashSessionTokenForTest is how tokens are hashed before they reach a
// store, for tests that plant a row a token must (not) find.
var HashSessionTokenForTest = hashSessionToken
