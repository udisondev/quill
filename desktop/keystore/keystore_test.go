package keystore

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.key")

	// Create new key without passphrase.
	key, err := Create(path, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if len(key) != ed25519.PrivateKeySize {
		t.Errorf("key size = %d, want %d", len(key), ed25519.PrivateKeySize)
	}

	// Check file permissions.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("file permissions = %o, want 0600", perm)
	}

	// Load key.
	loaded, err := Load(path, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !key.Equal(loaded) {
		t.Error("loaded key does not match created key")
	}
}

func TestCreateAndLoadEncrypted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "encrypted.key")
	passphrase := "test-passphrase-123"

	// Create encrypted key.
	key, err := Create(path, passphrase)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Check that file is encrypted.
	encrypted, err := IsEncrypted(path)
	if err != nil {
		t.Fatalf("IsEncrypted: %v", err)
	}
	if !encrypted {
		t.Error("file should be encrypted")
	}

	// Load with correct passphrase.
	loaded, err := Load(path, passphrase)
	if err != nil {
		t.Fatalf("Load with correct passphrase: %v", err)
	}

	if !key.Equal(loaded) {
		t.Error("loaded key does not match created key")
	}
}

func TestLoadEncryptedWithWrongPassphrase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "encrypted.key")

	// Create encrypted key.
	if _, err := Create(path, "correct-passphrase"); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Try to load with wrong passphrase.
	_, err := Load(path, "wrong-passphrase")
	if err != ErrWrongPassphrase {
		t.Errorf("Load with wrong passphrase: got %v, want ErrWrongPassphrase", err)
	}
}

func TestLoadEncryptedWithoutPassphrase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "encrypted.key")

	// Create encrypted key.
	if _, err := Create(path, "some-passphrase"); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Try to load without passphrase.
	_, err := Load(path, "")
	if err != ErrPassphraseNeeded {
		t.Errorf("Load without passphrase: got %v, want ErrPassphraseNeeded", err)
	}
}

func TestLoadOrCreate_NewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.key")

	// File doesn't exist — should create.
	key, created, err := LoadOrCreate(path, "")
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}

	if !created {
		t.Error("expected created = true for new file")
	}

	if len(key) != ed25519.PrivateKeySize {
		t.Errorf("key size = %d, want %d", len(key), ed25519.PrivateKeySize)
	}

	// Verify file exists.
	if _, err := os.Stat(path); err != nil {
		t.Errorf("file should exist: %v", err)
	}
}

func TestLoadOrCreate_ExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.key")

	// Create key first.
	original, err := Create(path, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// LoadOrCreate should load existing.
	loaded, created, err := LoadOrCreate(path, "")
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}

	if created {
		t.Error("expected created = false for existing file")
	}

	if !original.Equal(loaded) {
		t.Error("loaded key does not match original")
	}
}

func TestLoadOrCreate_EncryptedNewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new-encrypted.key")
	passphrase := "my-secret"

	// Create encrypted key.
	key, created, err := LoadOrCreate(path, passphrase)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}

	if !created {
		t.Error("expected created = true")
	}

	// Load again.
	loaded, created2, err := LoadOrCreate(path, passphrase)
	if err != nil {
		t.Fatalf("LoadOrCreate second time: %v", err)
	}

	if created2 {
		t.Error("expected created = false for existing file")
	}

	if !key.Equal(loaded) {
		t.Error("keys don't match")
	}
}

func TestSave_InvalidKeySize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "invalid.key")

	err := Save(path, []byte("too-short"), "")
	if err != ErrInvalidKeySize {
		t.Errorf("Save with invalid key: got %v, want ErrInvalidKeySize", err)
	}
}

func TestIsEncrypted_PlainKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plain.key")

	if _, err := Create(path, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	encrypted, err := IsEncrypted(path)
	if err != nil {
		t.Fatalf("IsEncrypted: %v", err)
	}

	if encrypted {
		t.Error("plain key should not be detected as encrypted")
	}
}

func TestDefaultPath(t *testing.T) {
	path, err := DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath: %v", err)
	}

	if path == "" {
		t.Error("DefaultPath returned empty string")
	}

	if !filepath.IsAbs(path) {
		t.Errorf("DefaultPath should return absolute path, got %s", path)
	}

	if filepath.Base(path) != "identity.key" {
		t.Errorf("expected identity.key, got %s", filepath.Base(path))
	}
}

func TestLoad_NonExistentFile(t *testing.T) {
	_, err := Load("/nonexistent/path/key.key", "")
	if err == nil {
		t.Error("Load should fail for non-existent file")
	}
}

func TestEncryptDecrypt_RoundTrip(t *testing.T) {
	// Generate a test key.
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	passphrase := "test-passphrase"

	// Encrypt.
	encrypted, err := encrypt(key, passphrase)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	// Verify encrypted data is different from original.
	if string(encrypted) == string(key) {
		t.Error("encrypted data should differ from original")
	}

	// Decrypt.
	decrypted, err := decrypt(encrypted, passphrase)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}

	if !key.Equal(decrypted) {
		t.Error("decrypted key does not match original")
	}
}

func TestEncrypt_EmptyPassphrase(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)

	_, err := encrypt(key, "")
	if err != ErrEmptyPassphrase {
		t.Errorf("encrypt with empty passphrase: got %v, want ErrEmptyPassphrase", err)
	}
}

func TestDecrypt_EmptyPassphrase(t *testing.T) {
	_, err := decrypt(make([]byte, 120), "")
	if err != ErrEmptyPassphrase {
		t.Errorf("decrypt with empty passphrase: got %v, want ErrEmptyPassphrase", err)
	}
}

func TestDecrypt_CorruptedData(t *testing.T) {
	_, err := decrypt([]byte("too-short"), "passphrase")
	if err != ErrFileCorrupted {
		t.Errorf("decrypt with corrupted data: got %v, want ErrFileCorrupted", err)
	}
}

func TestKeySignAndVerify(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.key")

	// Create key.
	key, err := Create(path, "passphrase")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Sign a message.
	message := []byte("hello, world")
	signature := ed25519.Sign(key, message)

	// Verify with public key.
	pubKey := key.Public().(ed25519.PublicKey)
	if !ed25519.Verify(pubKey, message, signature) {
		t.Error("signature verification failed")
	}
}

func TestDirectoryCreation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deep", "identity.key")

	// Directory doesn't exist.
	if _, err := os.Stat(filepath.Dir(path)); err == nil {
		t.Fatal("directory should not exist yet")
	}

	// Create should create parent directories.
	if _, err := Create(path, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Verify file exists.
	if _, err := os.Stat(path); err != nil {
		t.Errorf("file should exist: %v", err)
	}
}
