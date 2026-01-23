// Package store предоставляет хранилища состояния для Quill Core.
package store

import (
	"crypto/ed25519"
	"fmt"
)

// PubkeySize — размер ed25519 public key.
const PubkeySize = ed25519.PublicKeySize // 32 bytes

// Pubkey представляет ed25519 public key как фиксированный массив.
// Используется как ключ в map (слайсы нельзя использовать как ключи).
type Pubkey [PubkeySize]byte

// String возвращает hex-представление первых 8 байт pubkey.
func (p Pubkey) String() string {
	return fmt.Sprintf("%x", p[:8])
}

// Bytes возвращает pubkey как slice.
func (p Pubkey) Bytes() []byte {
	return p[:]
}

// ToPubkey конвертирует байтовый слайс в Pubkey.
func ToPubkey(b []byte) (Pubkey, error) {
	if len(b) != PubkeySize {
		return Pubkey{}, fmt.Errorf("invalid pubkey size: got %d, want %d", len(b), PubkeySize)
	}
	var p Pubkey
	copy(p[:], b)
	return p, nil
}

// MustToPubkey конвертирует байтовый слайс в Pubkey.
// Паникует если размер неверный.
func MustToPubkey(b []byte) Pubkey {
	p, err := ToPubkey(b)
	if err != nil {
		panic(err)
	}
	return p
}
