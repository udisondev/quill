package core

import (
	"bytes"
	"crypto/tls"
	"sync"
	"testing"
)

// mockTLSProvider — мок для TLSProvider интерфейса.
type mockTLSProvider struct {
	nodeID string
}

func (m *mockTLSProvider) ServerTLSConfig() (*tls.Config, error) {
	return &tls.Config{}, nil
}

func (m *mockTLSProvider) ClientTLSConfig() (*tls.Config, error) {
	return &tls.Config{}, nil
}

func (m *mockTLSProvider) NodeID() string {
	return m.nodeID
}

func (m *mockTLSProvider) Reload() error {
	return nil
}

func newMockTLSProvider(nodeID string) *mockTLSProvider {
	return &mockTLSProvider{nodeID: nodeID}
}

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
			name: "key with only last byte set",
			key: func() EncryptionKey {
				var k EncryptionKey
				k[31] = 1
				return k
			}(),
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
		name     string
		key      EncryptionKey
		contains string
	}{
		{
			name:     "zero key",
			key:      EncryptionKey{},
			contains: "<empty>",
		},
		{
			name: "non-zero key shows masked value",
			key: func() EncryptionKey {
				var k EncryptionKey
				for i := range k {
					k[i] = byte(i)
				}
				return k
			}(),
			contains: "0001...",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.key.String()
			if tt.key.IsZero() {
				if got != tt.contains {
					t.Errorf("String() = %q, want %q", got, tt.contains)
				}
			} else {
				if len(got) < 10 {
					t.Errorf("String() = %q, expected masked format", got)
				}
			}
		})
	}
}

func TestNewMemberlistEncryption(t *testing.T) {
	validKey := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	provider := newMockTLSProvider("node-1")

	tests := []struct {
		name        string
		primaryKey  EncryptionKey
		tlsProvider TLSProvider
		wantErr     error
	}{
		{
			name:        "valid configuration",
			primaryKey:  validKey,
			tlsProvider: provider,
			wantErr:     nil,
		},
		{
			name:        "empty primary key",
			primaryKey:  EncryptionKey{},
			tlsProvider: provider,
			wantErr:     ErrEmptyEncryptionKey,
		},
		{
			name:        "nil TLS provider",
			primaryKey:  validKey,
			tlsProvider: nil,
			wantErr:     ErrNilTLSProvider,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewMemberlistEncryption(tt.primaryKey, tt.tlsProvider)

			if tt.wantErr != nil {
				if err != tt.wantErr {
					t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got.PrimaryKey() != tt.primaryKey {
				t.Errorf("PrimaryKey() = %v, want %v", got.PrimaryKey(), tt.primaryKey)
			}
		})
	}
}

func TestMemberlistEncryption_AllKeys(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	secondary1 := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17,
		16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}
	secondary2 := EncryptionKey{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
		2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2}

	provider := newMockTLSProvider("node-1")

	me, err := NewMemberlistEncryption(primary, provider,
		WithSecondaryKey(secondary1),
		WithSecondaryKey(secondary2),
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	keys := me.AllKeys()

	if len(keys) != 3 {
		t.Fatalf("expected 3 keys, got %d", len(keys))
	}

	// Первый ключ должен быть primary
	if !bytes.Equal(keys[0], primary[:]) {
		t.Errorf("first key should be primary")
	}

	// Остальные — secondary
	if !bytes.Equal(keys[1], secondary1[:]) {
		t.Errorf("second key should be secondary1")
	}

	if !bytes.Equal(keys[2], secondary2[:]) {
		t.Errorf("third key should be secondary2")
	}
}

func TestMemberlistEncryption_AddKey(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	newKey := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17,
		16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}

	provider := newMockTLSProvider("node-1")

	me, err := NewMemberlistEncryption(primary, provider)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	tests := []struct {
		name    string
		key     EncryptionKey
		wantErr error
	}{
		{
			name:    "add valid key",
			key:     newKey,
			wantErr: nil,
		},
		{
			name:    "add same key again",
			key:     newKey,
			wantErr: ErrKeyAlreadyExists,
		},
		{
			name:    "add primary key",
			key:     primary,
			wantErr: ErrKeyAlreadyExists,
		},
		{
			name:    "add zero key",
			key:     EncryptionKey{},
			wantErr: ErrEmptyEncryptionKey,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := me.AddKey(tt.key)
			if err != tt.wantErr {
				t.Errorf("AddKey() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestMemberlistEncryption_RemoveKey(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	secondary := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17,
		16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}
	nonExistent := EncryptionKey{3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
		3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3}

	provider := newMockTLSProvider("node-1")

	me, err := NewMemberlistEncryption(primary, provider, WithSecondaryKey(secondary))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	tests := []struct {
		name    string
		key     EncryptionKey
		wantErr error
	}{
		{
			name:    "remove primary key",
			key:     primary,
			wantErr: ErrCannotRemovePrimaryKey,
		},
		{
			name:    "remove non-existent key",
			key:     nonExistent,
			wantErr: ErrKeyNotFound,
		},
		{
			name:    "remove secondary key",
			key:     secondary,
			wantErr: nil,
		},
		{
			name:    "remove already removed key",
			key:     secondary,
			wantErr: ErrKeyNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := me.RemoveKey(tt.key)
			if err != tt.wantErr {
				t.Errorf("RemoveKey() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestMemberlistEncryption_RotateKey(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	secondary := EncryptionKey{32, 31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18, 17,
		16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}
	nonExistent := EncryptionKey{3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
		3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3}

	provider := newMockTLSProvider("node-1")

	t.Run("rotate to secondary key", func(t *testing.T) {
		me, err := NewMemberlistEncryption(primary, provider, WithSecondaryKey(secondary))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if err := me.RotateKey(secondary); err != nil {
			t.Fatalf("RotateKey() unexpected error: %v", err)
		}

		if me.PrimaryKey() != secondary {
			t.Errorf("PrimaryKey() = %v, want %v", me.PrimaryKey(), secondary)
		}

		// Старый primary должен быть в secondary
		keys := me.AllKeys()
		if len(keys) != 2 {
			t.Fatalf("expected 2 keys, got %d", len(keys))
		}

		if !bytes.Equal(keys[1], primary[:]) {
			t.Errorf("old primary should be in secondary keys")
		}
	})

	t.Run("rotate to non-existent key", func(t *testing.T) {
		me, err := NewMemberlistEncryption(primary, provider, WithSecondaryKey(secondary))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if err := me.RotateKey(nonExistent); err != ErrKeyNotFound {
			t.Errorf("RotateKey() error = %v, want %v", err, ErrKeyNotFound)
		}
	})

	t.Run("rotate to zero key", func(t *testing.T) {
		me, err := NewMemberlistEncryption(primary, provider, WithSecondaryKey(secondary))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if err := me.RotateKey(EncryptionKey{}); err != ErrEmptyEncryptionKey {
			t.Errorf("RotateKey() error = %v, want %v", err, ErrEmptyEncryptionKey)
		}
	})
}

func TestGenerateEncryptionKey(t *testing.T) {
	key1, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("GenerateEncryptionKey() error: %v", err)
	}

	if key1.IsZero() {
		t.Error("generated key should not be zero")
	}

	key2, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("GenerateEncryptionKey() error: %v", err)
	}

	if key1 == key2 {
		t.Error("two generated keys should be different")
	}
}

func TestParseEncryptionKey(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		wantErr bool
	}{
		{
			name:    "valid 32-byte key",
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
			data:    []byte{},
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

func TestMemberlistEncryption_NodeID(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	expectedNodeID := "test-node-42"
	provider := newMockTLSProvider(expectedNodeID)

	me, err := NewMemberlistEncryption(primary, provider)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if me.NodeID() != expectedNodeID {
		t.Errorf("NodeID() = %q, want %q", me.NodeID(), expectedNodeID)
	}
}

func TestMemberlistEncryption_TLSProvider(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	provider := newMockTLSProvider("node-1")

	me, err := NewMemberlistEncryption(primary, provider)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if me.TLSProvider() != provider {
		t.Error("TLSProvider() should return the provided TLSProvider")
	}
}

func TestWithSecondaryKey_IgnoresZeroKey(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	provider := newMockTLSProvider("node-1")

	me, err := NewMemberlistEncryption(primary, provider,
		WithSecondaryKey(EncryptionKey{}), // zero key should be ignored
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	keys := me.AllKeys()
	if len(keys) != 1 {
		t.Errorf("expected 1 key (primary only), got %d", len(keys))
	}
}

func TestMemberlistEncryption_ConcurrentAccess(t *testing.T) {
	primary := EncryptionKey{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
		17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	provider := newMockTLSProvider("node-1")

	me, err := NewMemberlistEncryption(primary, provider)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var wg sync.WaitGroup
	const goroutines = 10
	const iterations = 100

	// Горутины для чтения
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				_ = me.PrimaryKey()
				_ = me.AllKeys()
				_ = me.NodeID()
			}
		}()
	}

	// Горутины для записи (добавление/удаление ключей)
	for i := range goroutines {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range iterations {
				// Создаём уникальный ключ для каждой итерации
				key := EncryptionKey{byte(id), byte(j)}
				for k := 2; k < EncryptionKeySize; k++ {
					key[k] = byte(k)
				}

				_ = me.AddKey(key)
				_ = me.RemoveKey(key)
			}
		}(i)
	}

	wg.Wait()
}
