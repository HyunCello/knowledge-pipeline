package ingest

import (
	"crypto/sha256"
	"hash"

	"golang.org/x/crypto/pbkdf2"
)

// pbkdf2Key derives a key using PBKDF2 with the given hash function.
func pbkdf2Key(password, salt []byte, iterations, keyLen int, h func() hash.Hash) []byte {
	return pbkdf2.Key(password, salt, iterations, keyLen, h)
}

// Ensure sha256.New satisfies hash.Hash interface at compile time.
var _ hash.Hash = sha256.New()
