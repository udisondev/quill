package cluster

import (
	"crypto/tls"
	"testing"

	"github.com/quill-im/quill/pkg/core/tlsconf"
)

// mockTLSProvider реализует tlsconf.Provider для тестов.
type mockTLSProvider struct {
	nodeID string
}

func (m *mockTLSProvider) ServerTLSConfig() (*tls.Config, error) { return nil, nil }
func (m *mockTLSProvider) ClientTLSConfig() (*tls.Config, error) { return nil, nil }
func (m *mockTLSProvider) NodeID() string                        { return m.nodeID }
func (m *mockTLSProvider) Reload() error                         { return nil }

func TestEncryptionKey_IsZero(t *testing.T) {
	tests := []struct {
		name string
		key  EncryptionKey
		want bool
	}{
		{
			name: "zero key",
			key:  EncryptionKey{},
			want: true,
		},
		{
			name: "non-zero key",
			key:  EncryptionKey{1, 2, 3},
			want: false,
		},
		{
			name: "key with single non-zero byte",
			key:  EncryptionKey{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.key.IsZero(); got != tt.want {
				t.Errorf("IsZero() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEncryptionKey_String(t *testing.T) {
	tests := []struct {
		name string
		key  EncryptionKey
		want string
	}{
		{
			name: "zero key",
			key:  EncryptionKey{},
			want: "<empty>",
		},
		{
			name: "non-zero key",
			key:  EncryptionKey{0xab, 0xcd, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xef, 0x12},
			want: "abcd...ef12",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.key.String(); got != tt.want {
				t.Errorf("String() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGenerateEncryptionKey(t *testing.T) {
	key1, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("GenerateEncryptionKey() error = %v", err)
	}

	if key1.IsZero() {
		t.Error("generated key should not be zero")
	}

	// Проверяем что ключи уникальны
	key2, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("GenerateEncryptionKey() error = %v", err)
	}

	if key1 == key2 {
		t.Error("generated keys should be unique")
	}
}

func TestParseEncryptionKey(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		wantErr bool
	}{
		{
			name:    "valid 32 bytes",
			data:    make([]byte, 32),
			wantErr: false,
		},
		{
			name:    "too short",
			data:    make([]byte, 16),
			wantErr: true,
		},
		{
			name:    "too long",
			data:    make([]byte, 64),
			wantErr: true,
		},
		{
			name:    "empty",
			data:    nil,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseEncryptionKey(tt.data)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseEncryptionKey() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestNewMemberlistEncryption(t *testing.T) {
	provider := &mockTLSProvider{nodeID: "test-node"}

	tests := []struct {
		name        string
		primaryKey  EncryptionKey
		tlsProvider any
		wantErr     error
	}{
		{
			name:        "valid",
			primaryKey:  EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32},
			tlsProvider: provider,
			wantErr:     nil,
		},
		{
			name:        "zero primary key",
			primaryKey:  EncryptionKey{},
			tlsProvider: provider,
			wantErr:     ErrEmptyEncryptionKey,
		},
		{
			name:        "nil TLS provider",
			primaryKey:  EncryptionKey{1},
			tlsProvider: nil,
			wantErr:     ErrNilTLSProvider,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tlsProv tlsconf.Provider
			if tt.tlsProvider != nil {
				tlsProv = tt.tlsProvider.(*mockTLSProvider)
			}

			_, err := NewMemberlistEncryption(tt.primaryKey, tlsProv)
			if err != tt.wantErr {
				t.Errorf("NewMemberlistEncryption() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestMemberlistEncryption_AllKeys(t *testing.T) {
	provider := &mockTLSProvider{nodeID: "test-node"}
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	secondary := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}

	enc, err := NewMemberlistEncryption(primary, provider, WithSecondaryKey(secondary))
	if err != nil {
		t.Fatalf("NewMemberlistEncryption() error = %v", err)
	}

	keys := enc.AllKeys()
	if len(keys) != 2 {
		t.Errorf("AllKeys() length = %d, want 2", len(keys))
	}

	// Primary должен быть первым
	if len(keys[0]) != EncryptionKeySize {
		t.Errorf("first key size = %d, want %d", len(keys[0]), EncryptionKeySize)
	}
}

func TestMemberlistEncryption_AddKey(t *testing.T) {
	provider := &mockTLSProvider{nodeID: "test-node"}
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}

	enc, err := NewMemberlistEncryption(primary, provider)
	if err != nil {
		t.Fatalf("NewMemberlistEncryption() error = %v", err)
	}

	newKey := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}

	// Добавляем новый ключ
	if err := enc.AddKey(newKey); err != nil {
		t.Errorf("AddKey() error = %v", err)
	}

	// Проверяем что ключ добавлен
	keys := enc.AllKeys()
	if len(keys) != 2 {
		t.Errorf("AllKeys() length = %d, want 2", len(keys))
	}

	// Добавление существующего ключа должно вернуть ошибку
	if err := enc.AddKey(newKey); err != ErrKeyAlreadyExists {
		t.Errorf("AddKey() duplicate error = %v, want %v", err, ErrKeyAlreadyExists)
	}

	// Добавление primary ключа должно вернуть ошибку
	if err := enc.AddKey(primary); err != ErrKeyAlreadyExists {
		t.Errorf("AddKey() primary error = %v, want %v", err, ErrKeyAlreadyExists)
	}

	// Добавление пустого ключа
	if err := enc.AddKey(EncryptionKey{}); err != ErrEmptyEncryptionKey {
		t.Errorf("AddKey() empty error = %v, want %v", err, ErrEmptyEncryptionKey)
	}
}

func TestMemberlistEncryption_RemoveKey(t *testing.T) {
	provider := &mockTLSProvider{nodeID: "test-node"}
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	secondary := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}

	enc, err := NewMemberlistEncryption(primary, provider, WithSecondaryKey(secondary))
	if err != nil {
		t.Fatalf("NewMemberlistEncryption() error = %v", err)
	}

	// Удаление secondary ключа
	if err := enc.RemoveKey(secondary); err != nil {
		t.Errorf("RemoveKey() error = %v", err)
	}

	keys := enc.AllKeys()
	if len(keys) != 1 {
		t.Errorf("AllKeys() length = %d, want 1", len(keys))
	}

	// Удаление primary ключа должно вернуть ошибку
	if err := enc.RemoveKey(primary); err != ErrCannotRemovePrimaryKey {
		t.Errorf("RemoveKey() primary error = %v, want %v", err, ErrCannotRemovePrimaryKey)
	}

	// Удаление несуществующего ключа
	if err := enc.RemoveKey(secondary); err != ErrKeyNotFound {
		t.Errorf("RemoveKey() not found error = %v, want %v", err, ErrKeyNotFound)
	}
}

func TestMemberlistEncryption_RotateKey(t *testing.T) {
	provider := &mockTLSProvider{nodeID: "test-node"}
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	secondary := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}

	enc, err := NewMemberlistEncryption(primary, provider, WithSecondaryKey(secondary))
	if err != nil {
		t.Fatalf("NewMemberlistEncryption() error = %v", err)
	}

	// Ротация на secondary
	if err := enc.RotateKey(secondary); err != nil {
		t.Errorf("RotateKey() error = %v", err)
	}

	// Проверяем что новый primary = secondary
	if enc.PrimaryKey() != secondary {
		t.Error("primary key should be secondary after rotation")
	}

	// Старый primary должен быть в secondary
	keys := enc.AllKeys()
	if len(keys) != 2 {
		t.Errorf("AllKeys() length = %d, want 2", len(keys))
	}

	// Ротация на несуществующий ключ
	unknown := EncryptionKey{99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99}
	if err := enc.RotateKey(unknown); err != ErrKeyNotFound {
		t.Errorf("RotateKey() not found error = %v, want %v", err, ErrKeyNotFound)
	}

	// Ротация на пустой ключ
	if err := enc.RotateKey(EncryptionKey{}); err != ErrEmptyEncryptionKey {
		t.Errorf("RotateKey() empty error = %v, want %v", err, ErrEmptyEncryptionKey)
	}
}

func TestMemberlistEncryption_ThreadSafety(t *testing.T) {
	provider := &mockTLSProvider{nodeID: "test-node"}
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}

	enc, err := NewMemberlistEncryption(primary, provider)
	if err != nil {
		t.Fatalf("NewMemberlistEncryption() error = %v", err)
	}

	done := make(chan struct{})
	const goroutines = 10
	const iterations = 100

	// Запускаем несколько горутин для конкурентного доступа
	for range goroutines {
		go func() {
			for range iterations {
				_ = enc.PrimaryKey()
				_ = enc.AllKeys()
			}
			done <- struct{}{}
		}()
	}

	// Ждём завершения всех горутин
	for range goroutines {
		<-done
	}
}
