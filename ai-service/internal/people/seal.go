// Sealing of secrets the database has to hand back, such as one-time code
// secrets: AES-256-GCM, bound to the person they belong to.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
)

const sealKeyBytes = 32

// Sealer seals and opens small secrets with one service key.
type Sealer struct {
	aead cipher.AEAD
}

// NewSealer takes a 32-byte key. AES would also take shorter ones, so the
// length is checked here.
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != sealKeyBytes {
		return nil, fmt.Errorf("sealing key must be %d bytes, got %d", sealKeyBytes, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("sealing key: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("sealing key: %w", err)
	}
	return &Sealer{aead: aead}, nil
}

// Seal returns the nonce followed by the ciphertext.
func (s *Sealer) Seal(plain []byte, userID int64) []byte {
	return s.aead.Seal(nil, nil, plain, owner(userID))
}

// Open returns what Seal was given. It fails for any other person, so a sealed
// value copied onto another row is useless.
func (s *Sealer) Open(sealed []byte, userID int64) ([]byte, error) {
	plain, err := s.aead.Open(nil, nil, sealed, owner(userID))
	if err != nil {
		return nil, fmt.Errorf("open sealed value: %w", err)
	}
	return plain, nil
}

func owner(userID int64) []byte {
	return binary.BigEndian.AppendUint64(nil, uint64(userID))
}
