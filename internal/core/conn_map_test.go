package core

import (
	"sync"
	"testing"
)

func TestConnMap_Add(t *testing.T) {
	tests := []struct {
		name     string
		ops      []struct{ pubkey Pubkey; nodeID string }
		wantSize int
	}{
		{
			name:     "empty",
			ops:      nil,
			wantSize: 0,
		},
		{
			name: "single add",
			ops: []struct{ pubkey Pubkey; nodeID string }{
				{testPubkey(1), "node1"},
			},
			wantSize: 1,
		},
		{
			name: "same pubkey different nodes",
			ops: []struct{ pubkey Pubkey; nodeID string }{
				{testPubkey(1), "node1"},
				{testPubkey(1), "node2"},
				{testPubkey(1), "node3"},
			},
			wantSize: 1,
		},
		{
			name: "different pubkeys",
			ops: []struct{ pubkey Pubkey; nodeID string }{
				{testPubkey(1), "node1"},
				{testPubkey(2), "node1"},
				{testPubkey(3), "node2"},
			},
			wantSize: 3,
		},
		{
			name: "idempotent add",
			ops: []struct{ pubkey Pubkey; nodeID string }{
				{testPubkey(1), "node1"},
				{testPubkey(1), "node1"}, // duplicate
				{testPubkey(1), "node1"}, // duplicate
			},
			wantSize: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewConnMap()
			for _, op := range tt.ops {
				m.Add(op.pubkey, op.nodeID)
			}

			if got := m.Size(); got != tt.wantSize {
				t.Errorf("Size() = %d, want %d", got, tt.wantSize)
			}
		})
	}
}

func TestConnMap_Get(t *testing.T) {
	m := NewConnMap()
	pk1 := testPubkey(1)
	pk2 := testPubkey(2)

	// Get на пустой map
	if got := m.Get(pk1); got != nil {
		t.Errorf("Get(empty) = %v, want nil", got)
	}

	// Добавляем записи
	m.Add(pk1, "node1")
	m.Add(pk1, "node2")
	m.Add(pk1, "node3")
	m.Add(pk2, "node1")

	// Проверяем pk1
	nodes := m.Get(pk1)
	if len(nodes) != 3 {
		t.Errorf("Get(pk1) len = %d, want 3", len(nodes))
	}

	// Проверяем что возвращается копия
	nodes[0] = "modified"
	original := m.Get(pk1)
	if original[0] == "modified" {
		t.Error("Get() should return a copy, not the original slice")
	}
}

func TestConnMap_Remove(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(*ConnMap)
		remove     struct{ pubkey Pubkey; nodeID string }
		wantSize   int
		wantNodes  []string
		checkPubkey Pubkey
	}{
		{
			name: "remove single node",
			setup: func(m *ConnMap) {
				m.Add(testPubkey(1), "node1")
				m.Add(testPubkey(1), "node2")
			},
			remove:      struct{ pubkey Pubkey; nodeID string }{testPubkey(1), "node1"},
			wantSize:    1,
			wantNodes:   []string{"node2"},
			checkPubkey: testPubkey(1),
		},
		{
			name: "remove last node deletes pubkey",
			setup: func(m *ConnMap) {
				m.Add(testPubkey(1), "node1")
			},
			remove:      struct{ pubkey Pubkey; nodeID string }{testPubkey(1), "node1"},
			wantSize:    0,
			wantNodes:   nil,
			checkPubkey: testPubkey(1),
		},
		{
			name: "remove non-existent node",
			setup: func(m *ConnMap) {
				m.Add(testPubkey(1), "node1")
			},
			remove:      struct{ pubkey Pubkey; nodeID string }{testPubkey(1), "node2"},
			wantSize:    1,
			wantNodes:   []string{"node1"},
			checkPubkey: testPubkey(1),
		},
		{
			name: "remove from non-existent pubkey",
			setup: func(m *ConnMap) {
				m.Add(testPubkey(1), "node1")
			},
			remove:      struct{ pubkey Pubkey; nodeID string }{testPubkey(2), "node1"},
			wantSize:    1,
			wantNodes:   nil,
			checkPubkey: testPubkey(2),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewConnMap()
			tt.setup(m)

			m.Remove(tt.remove.pubkey, tt.remove.nodeID)

			if got := m.Size(); got != tt.wantSize {
				t.Errorf("Size() = %d, want %d", got, tt.wantSize)
			}

			gotNodes := m.Get(tt.checkPubkey)
			if len(gotNodes) != len(tt.wantNodes) {
				t.Errorf("Get() = %v, want %v", gotNodes, tt.wantNodes)
			}
		})
	}
}

func TestConnMap_RemoveNode(t *testing.T) {
	m := NewConnMap()

	// Несколько клиентов подключены к node1
	m.Add(testPubkey(1), "node1")
	m.Add(testPubkey(2), "node1")
	m.Add(testPubkey(3), "node1")

	// Некоторые также к node2
	m.Add(testPubkey(1), "node2")
	m.Add(testPubkey(2), "node2")

	if got := m.TotalConnections(); got != 5 {
		t.Errorf("TotalConnections() before = %d, want 5", got)
	}

	// Удаляем node1
	removed := m.RemoveNode("node1")
	if removed != 3 {
		t.Errorf("RemoveNode() = %d, want 3", removed)
	}

	// pk3 должен быть удалён полностью (был только на node1)
	if m.Has(testPubkey(3)) {
		t.Error("pk3 should be removed")
	}

	// pk1 и pk2 должны остаться (есть на node2)
	if !m.Has(testPubkey(1)) || !m.Has(testPubkey(2)) {
		t.Error("pk1 and pk2 should remain")
	}

	if got := m.TotalConnections(); got != 2 {
		t.Errorf("TotalConnections() after = %d, want 2", got)
	}
}

func TestConnMap_Has(t *testing.T) {
	m := NewConnMap()
	pk := testPubkey(1)

	if m.Has(pk) {
		t.Error("Has() should return false for empty map")
	}

	m.Add(pk, "node1")

	if !m.Has(pk) {
		t.Error("Has() should return true after Add")
	}

	m.Remove(pk, "node1")

	if m.Has(pk) {
		t.Error("Has() should return false after Remove")
	}
}

func TestConnMap_HasOnNode(t *testing.T) {
	m := NewConnMap()
	pk := testPubkey(1)

	m.Add(pk, "node1")
	m.Add(pk, "node2")

	if !m.HasOnNode(pk, "node1") {
		t.Error("HasOnNode(node1) should return true")
	}
	if !m.HasOnNode(pk, "node2") {
		t.Error("HasOnNode(node2) should return true")
	}
	if m.HasOnNode(pk, "node3") {
		t.Error("HasOnNode(node3) should return false")
	}
}

func TestConnMap_Clear(t *testing.T) {
	m := NewConnMap()
	m.Add(testPubkey(1), "node1")
	m.Add(testPubkey(2), "node2")

	m.Clear()

	if m.Size() != 0 {
		t.Errorf("Size() after Clear = %d, want 0", m.Size())
	}
}

func TestConnMap_Concurrent(t *testing.T) {
	m := NewConnMap()
	var wg sync.WaitGroup

	// Параллельные операции
	for i := range 100 {
		wg.Add(3)

		go func(i int) {
			defer wg.Done()
			pk := testPubkey(byte(i % 10))
			m.Add(pk, "node1")
		}(i)

		go func(i int) {
			defer wg.Done()
			pk := testPubkey(byte(i % 10))
			m.Get(pk)
		}(i)

		go func(i int) {
			defer wg.Done()
			pk := testPubkey(byte(i % 10))
			m.Remove(pk, "node1")
		}(i)
	}

	wg.Wait()
	// Если нет data race — тест пройден
}

func TestToPubkey(t *testing.T) {
	tests := []struct {
		name    string
		input   []byte
		wantErr bool
	}{
		{
			name:    "valid 32 bytes",
			input:   make([]byte, 32),
			wantErr: false,
		},
		{
			name:    "too short",
			input:   make([]byte, 31),
			wantErr: true,
		},
		{
			name:    "too long",
			input:   make([]byte, 33),
			wantErr: true,
		},
		{
			name:    "empty",
			input:   nil,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ToPubkey(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ToPubkey() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestPubkey_String(t *testing.T) {
	pk := testPubkey(0x42)
	s := pk.String()

	if len(s) != 16 { // 8 bytes * 2 hex chars
		t.Errorf("String() len = %d, want 16", len(s))
	}
}

// testPubkey создаёт тестовый pubkey заполненный указанным байтом.
func testPubkey(fill byte) Pubkey {
	var pk Pubkey
	for i := range pk {
		pk[i] = fill
	}
	return pk
}
