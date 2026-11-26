package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// newVerifier is a PKCE code verifier: base64url of 32 random bytes.
func newVerifier() string { return randomBase64URL(32) }

// challenge is the S256 code challenge of a verifier.
func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// newState is the OAuth state that ties the callback to this sign-in.
func newState() string { return randomBase64URL(16) }

func randomBase64URL(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand panics instead)
	return base64.RawURLEncoding.EncodeToString(b)
}
