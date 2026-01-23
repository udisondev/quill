package protocol

import (
	"crypto/ed25519"
	"errors"
	"fmt"
)

// PubkeySize размер ed25519 public key в байтах.
const PubkeySize = 32

// ErrInvalidPubkeySize возвращается когда размер pubkey невалиден.
var ErrInvalidPubkeySize = errors.New("invalid pubkey size")

// Pubkey представляет ed25519 public key (32 bytes).
type Pubkey [PubkeySize]byte

// PubkeyFromBytes создаёт Pubkey из slice.
func PubkeyFromBytes(b []byte) (Pubkey, error) {
	if len(b) != PubkeySize {
		return Pubkey{}, fmt.Errorf("%w: got %d, want %d", ErrInvalidPubkeySize, len(b), PubkeySize)
	}
	var pk Pubkey
	copy(pk[:], b)
	return pk, nil
}

// PubkeyFromEd25519 создаёт Pubkey из ed25519.PublicKey.
func PubkeyFromEd25519(pub ed25519.PublicKey) (Pubkey, error) {
	return PubkeyFromBytes(pub)
}

// Bytes возвращает pubkey как slice.
func (p Pubkey) Bytes() []byte {
	return p[:]
}

// Ed25519 возвращает pubkey как ed25519.PublicKey.
func (p Pubkey) Ed25519() ed25519.PublicKey {
	return ed25519.PublicKey(p[:])
}

// IsZero возвращает true если pubkey нулевой.
func (p Pubkey) IsZero() bool {
	return p == Pubkey{}
}

// String возвращает hex представление pubkey (первые 8 символов).
func (p Pubkey) String() string {
	return fmt.Sprintf("%x", p[:4])
}
