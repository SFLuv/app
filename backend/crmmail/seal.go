// Package crmmail connects people's sfluv.org Gmail accounts to the CRM: the
// Google sign-in, the sealed tokens, a Gmail API client that only talks to
// Google, and the parsing and building of messages.
//
// Nothing here stores mail. The handlers read mailboxes live with the
// person's own token and keep only the threads someone links to a record.
package crmmail

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// EnvKey holds the key that encrypts every Gmail token at rest: 32 bytes, as
// 64 hex characters. Without it nothing can be connected, rather than tokens
// being stored in the clear.
const EnvKey = "CONNECTORS_ENCRYPTION_KEY"

// Key reads and validates the encryption key.
func Key() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv(EnvKey))
	if raw == "" {
		return nil, fmt.Errorf("%s is not set, so Gmail accounts can't be connected", EnvKey)
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(raw, "0x"))
	if err != nil {
		return nil, fmt.Errorf("%s is not hex: %w", EnvKey, err)
	}
	if len(decoded) != 32 {
		return nil, fmt.Errorf("%s decodes to %d bytes, want 32 (a 64-character hex string)", EnvKey, len(decoded))
	}
	return decoded, nil
}

// Seal encrypts a secret for one row and column. The aad names them, so a
// sealed value moved to another row or column fails to open instead of
// working there. The blob is nonce ‖ ciphertext, hex encoded.
func Seal(key []byte, aad, plaintext string) (string, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("error drawing a nonce: %w", err)
	}
	sealed := aead.Seal(nil, nonce, []byte(plaintext), []byte(aad))
	return hex.EncodeToString(append(nonce, sealed...)), nil
}

// Open decrypts what Seal produced for the same aad.
func Open(key []byte, aad, blob string) (string, error) {
	if blob == "" {
		return "", nil
	}
	aead, err := newAEAD(key)
	if err != nil {
		return "", err
	}
	raw, err := hex.DecodeString(blob)
	if err != nil {
		return "", fmt.Errorf("sealed value is not hex: %w", err)
	}
	if len(raw) < aead.NonceSize() {
		return "", fmt.Errorf("sealed value is too short")
	}
	plaintext, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(aad))
	if err != nil {
		return "", fmt.Errorf("sealed value doesn't open (wrong key, or it was moved): %w", err)
	}
	return string(plaintext), nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
