package client

import (
	"context"
	"testing"
)

// mockAccessStore реализует AccessStore для тестов.
type mockAccessStore struct {
	mode      AccessMode
	blacklist map[Pubkey]bool
	whitelist map[Pubkey]bool
}

func newMockAccessStore() *mockAccessStore {
	return &mockAccessStore{
		mode:      AccessModeOpen,
		blacklist: make(map[Pubkey]bool),
		whitelist: make(map[Pubkey]bool),
	}
}

func (m *mockAccessStore) GetMode(ctx context.Context) (AccessMode, error) {
	return m.mode, nil
}

func (m *mockAccessStore) SetMode(ctx context.Context, mode AccessMode) error {
	m.mode = mode
	return nil
}

func (m *mockAccessStore) IsBlacklisted(ctx context.Context, pubkey Pubkey) (bool, error) {
	return m.blacklist[pubkey], nil
}

func (m *mockAccessStore) AddBlacklist(ctx context.Context, pubkey Pubkey) error {
	if m.blacklist[pubkey] {
		return ErrAlreadyInBlacklist
	}
	m.blacklist[pubkey] = true
	return nil
}

func (m *mockAccessStore) RemoveBlacklist(ctx context.Context, pubkey Pubkey) error {
	if !m.blacklist[pubkey] {
		return ErrNotInBlacklist
	}
	delete(m.blacklist, pubkey)
	return nil
}

func (m *mockAccessStore) ListBlacklist(ctx context.Context) ([]Pubkey, error) {
	var result []Pubkey
	for pk := range m.blacklist {
		result = append(result, pk)
	}
	return result, nil
}

func (m *mockAccessStore) IsWhitelisted(ctx context.Context, pubkey Pubkey) (bool, error) {
	return m.whitelist[pubkey], nil
}

func (m *mockAccessStore) AddWhitelist(ctx context.Context, pubkey Pubkey) error {
	if m.whitelist[pubkey] {
		return ErrAlreadyInWhitelist
	}
	m.whitelist[pubkey] = true
	return nil
}

func (m *mockAccessStore) RemoveWhitelist(ctx context.Context, pubkey Pubkey) error {
	if !m.whitelist[pubkey] {
		return ErrNotInWhitelist
	}
	delete(m.whitelist, pubkey)
	return nil
}

func (m *mockAccessStore) ListWhitelist(ctx context.Context) ([]Pubkey, error) {
	var result []Pubkey
	for pk := range m.whitelist {
		result = append(result, pk)
	}
	return result, nil
}

func testPubkey(id byte) Pubkey {
	var pk Pubkey
	pk[0] = id
	return pk
}

func TestAccessController_ModeOpen(t *testing.T) {
	store := newMockAccessStore()
	ctrl, err := NewAccessController(store)
	if err != nil {
		t.Fatalf("NewAccessController: %v", err)
	}

	ctx := context.Background()
	pk := testPubkey(1)

	// В режиме Open все разрешены
	if !ctrl.CanConnect(ctx, pk) {
		t.Error("expected CanConnect=true in ModeOpen")
	}

	// Добавляем в blacklist
	if err := ctrl.AddToBlacklist(ctx, pk); err != nil {
		t.Fatalf("AddToBlacklist: %v", err)
	}

	// Теперь заблокирован
	if ctrl.CanConnect(ctx, pk) {
		t.Error("expected CanConnect=false after blacklist")
	}

	decision := ctrl.Check(ctx, pk)
	if decision != AccessDecisionDeny {
		t.Errorf("expected DecisionDeny, got %v", decision)
	}
}

func TestAccessController_ModeWhitelistOnly(t *testing.T) {
	store := newMockAccessStore()
	ctrl, err := NewAccessController(store)
	if err != nil {
		t.Fatalf("NewAccessController: %v", err)
	}

	ctx := context.Background()
	pk1 := testPubkey(1)
	pk2 := testPubkey(2)

	// Переключаем в whitelist режим
	if err := ctrl.SetMode(ctx, AccessModeWhitelistOnly); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	// Никто не разрешён
	if ctrl.CanConnect(ctx, pk1) {
		t.Error("expected CanConnect=false in WhitelistOnly without whitelist")
	}

	// Добавляем pk1 в whitelist
	if err := ctrl.AddToWhitelist(ctx, pk1); err != nil {
		t.Fatalf("AddToWhitelist: %v", err)
	}

	// pk1 разрешён, pk2 нет
	if !ctrl.CanConnect(ctx, pk1) {
		t.Error("expected CanConnect=true for whitelisted")
	}
	if ctrl.CanConnect(ctx, pk2) {
		t.Error("expected CanConnect=false for non-whitelisted")
	}
}

func TestAccessController_ModeDoNotDisturb(t *testing.T) {
	store := newMockAccessStore()
	ctrl, err := NewAccessController(store)
	if err != nil {
		t.Fatalf("NewAccessController: %v", err)
	}

	ctx := context.Background()
	pk := testPubkey(1)

	// Добавляем в whitelist
	if err := ctrl.AddToWhitelist(ctx, pk); err != nil {
		t.Fatalf("AddToWhitelist: %v", err)
	}

	// Переключаем в DND
	if err := ctrl.SetMode(ctx, AccessModeDoNotDisturb); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	// DND блокирует всех, даже из whitelist
	if ctrl.CanConnect(ctx, pk) {
		t.Error("expected CanConnect=false in DoNotDisturb")
	}

	decision := ctrl.Check(ctx, pk)
	if decision != AccessDecisionDenyDND {
		t.Errorf("expected DecisionDenyDND, got %v", decision)
	}
}

func TestAccessController_BlacklistPriority(t *testing.T) {
	store := newMockAccessStore()
	ctrl, err := NewAccessController(store)
	if err != nil {
		t.Fatalf("NewAccessController: %v", err)
	}

	ctx := context.Background()
	pk := testPubkey(1)

	// Добавляем в whitelist и blacklist
	if err := ctrl.AddToWhitelist(ctx, pk); err != nil {
		t.Fatalf("AddToWhitelist: %v", err)
	}
	if err := ctrl.AddToBlacklist(ctx, pk); err != nil {
		t.Fatalf("AddToBlacklist: %v", err)
	}

	// Blacklist имеет приоритет
	if ctrl.CanConnect(ctx, pk) {
		t.Error("expected blacklist to have priority over whitelist")
	}
}

func TestAccessController_OnBlocked(t *testing.T) {
	store := newMockAccessStore()
	ctrl, err := NewAccessController(store)
	if err != nil {
		t.Fatalf("NewAccessController: %v", err)
	}

	ctx := context.Background()
	pk := testPubkey(1)

	var blockedPubkey Pubkey
	ctrl.SetOnBlocked(func(pubkey Pubkey) {
		blockedPubkey = pubkey
	})

	if err := ctrl.AddToBlacklist(ctx, pk); err != nil {
		t.Fatalf("AddToBlacklist: %v", err)
	}

	if blockedPubkey != pk {
		t.Error("expected OnBlocked callback to be called")
	}
}

func TestPubkeyFromBytes(t *testing.T) {
	tests := []struct {
		name    string
		input   []byte
		wantErr bool
	}{
		{"valid", make([]byte, 32), false},
		{"too short", make([]byte, 31), true},
		{"too long", make([]byte, 33), true},
		{"empty", nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := PubkeyFromBytes(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("PubkeyFromBytes() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestAccessMode_Valid(t *testing.T) {
	tests := []struct {
		mode  AccessMode
		valid bool
	}{
		{AccessModeOpen, true},
		{AccessModeWhitelistOnly, true},
		{AccessModeDoNotDisturb, true},
		{AccessMode(-1), false},
		{AccessMode(100), false},
	}

	for _, tt := range tests {
		if tt.mode.Valid() != tt.valid {
			t.Errorf("Mode(%d).Valid() = %v, want %v", tt.mode, tt.mode.Valid(), tt.valid)
		}
	}
}
