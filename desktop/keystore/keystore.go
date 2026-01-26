// Package keystore provides identity key management for the desktop application.
package keystore

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

// Argon2id parameters (OWASP recommendations).
const (
	argon2Memory      = 64 * 1024 // 64 MB
	argon2Iterations  = 3
	argon2Parallelism = 4
	argon2KeyLen      = chacha20poly1305.KeySize // 32 bytes
)

// Sizes for encrypted format.
const (
	saltSize  = 16
	nonceSize = chacha20poly1305.NonceSizeX // 24 bytes for XChaCha20-Poly1305
)

// Errors.
var (
	ErrInvalidKeySize   = errors.New("invalid key size")
	ErrWrongPassphrase  = errors.New("wrong passphrase or corrupted file")
	ErrEmptyPassphrase  = errors.New("passphrase cannot be empty")
	ErrFileCorrupted    = errors.New("key file corrupted")
	ErrPassphraseNeeded = errors.New("passphrase required for encrypted key")
)

// DefaultPath returns the default key file path (~/.quill/identity.key).
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home directory: %w", err)
	}
	return filepath.Join(home, ".quill", "identity.key"), nil
}

// LoadOrCreate loads an existing key from path or creates a new one.
// If passphrase is non-empty, the key is encrypted/decrypted with it.
// Returns the ed25519 private key and a boolean indicating if a new key was created.
func LoadOrCreate(path, passphrase string) (ed25519.PrivateKey, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			key, err := Create(path, passphrase)
			if err != nil {
				return nil, false, err
			}
			return key, true, nil
		}
		return nil, false, fmt.Errorf("read key file: %w", err)
	}

	key, err := loadFromData(data, passphrase)
	if err != nil {
		return nil, false, fmt.Errorf("load key: %w", err)
	}

	return key, false, nil
}

// Load loads an existing key from path.
// If passphrase is non-empty, attempts to decrypt it.
func Load(path, passphrase string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read key file: %w", err)
	}

	return loadFromData(data, passphrase)
}

// Create generates a new ed25519 key and saves it to path.
// If passphrase is non-empty, the key is encrypted.
func Create(path, passphrase string) (ed25519.PrivateKey, error) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}

	if err := Save(path, privateKey, passphrase); err != nil {
		return nil, err
	}

	return privateKey, nil
}

// Save saves an ed25519 private key to path.
// If passphrase is non-empty, the key is encrypted.
func Save(path string, key ed25519.PrivateKey, passphrase string) error {
	if len(key) != ed25519.PrivateKeySize {
		return ErrInvalidKeySize
	}

	// Ensure parent directory exists.
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	var data []byte
	var err error

	if passphrase == "" {
		data = key
	} else {
		data, err = encrypt(key, passphrase)
		if err != nil {
			return fmt.Errorf("encrypt key: %w", err)
		}
	}

	// Write with restrictive permissions (0600 = owner read/write only).
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("write key file: %w", err)
	}

	return nil
}

// IsEncrypted checks if a key file is encrypted.
func IsEncrypted(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read key file: %w", err)
	}
	return isEncryptedData(data), nil
}

// loadFromData loads a key from raw data.
func loadFromData(data []byte, passphrase string) (ed25519.PrivateKey, error) {
	if isEncryptedData(data) {
		if passphrase == "" {
			return nil, ErrPassphraseNeeded
		}
		return decrypt(data, passphrase)
	}

	// Plain key.
	if len(data) != ed25519.PrivateKeySize {
		return nil, ErrInvalidKeySize
	}
	return data, nil
}

// isEncryptedData checks if data looks like encrypted format.
// Encrypted format: salt (16) + nonce (24) + ciphertext (64 + 16 overhead) = 120 bytes.
func isEncryptedData(data []byte) bool {
	minEncryptedSize := saltSize + nonceSize + ed25519.PrivateKeySize + chacha20poly1305.Overhead
	return len(data) == minEncryptedSize
}

// encrypt encrypts a private key with a passphrase using Argon2id + XChaCha20-Poly1305.
func encrypt(key ed25519.PrivateKey, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrEmptyPassphrase
	}

	// Generate salt.
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}

	// Derive key using Argon2id.
	derivedKey := argon2.IDKey(
		[]byte(passphrase),
		salt,
		argon2Iterations,
		argon2Memory,
		argon2Parallelism,
		argon2KeyLen,
	)

	// Create XChaCha20-Poly1305 cipher.
	aead, err := chacha20poly1305.NewX(derivedKey)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}

	// Generate nonce.
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}

	// Encrypt.
	ciphertext := aead.Seal(nil, nonce, key, nil)

	// Format: salt + nonce + ciphertext.
	result := make([]byte, 0, saltSize+nonceSize+len(ciphertext))
	result = append(result, salt...)
	result = append(result, nonce...)
	result = append(result, ciphertext...)

	return result, nil
}

// decrypt decrypts a private key with a passphrase.
func decrypt(data []byte, passphrase string) (ed25519.PrivateKey, error) {
	if passphrase == "" {
		return nil, ErrEmptyPassphrase
	}

	minSize := saltSize + nonceSize + chacha20poly1305.Overhead
	if len(data) < minSize {
		return nil, ErrFileCorrupted
	}

	salt := data[:saltSize]
	nonce := data[saltSize : saltSize+nonceSize]
	ciphertext := data[saltSize+nonceSize:]

	// Derive key using Argon2id.
	derivedKey := argon2.IDKey(
		[]byte(passphrase),
		salt,
		argon2Iterations,
		argon2Memory,
		argon2Parallelism,
		argon2KeyLen,
	)

	// Create XChaCha20-Poly1305 cipher.
	aead, err := chacha20poly1305.NewX(derivedKey)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}

	// Decrypt.
	plaintext, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, ErrWrongPassphrase
	}

	if len(plaintext) != ed25519.PrivateKeySize {
		return nil, ErrFileCorrupted
	}

	return plaintext, nil
}
