package store

import (
	"crypto/ed25519"
	"crypto/rand"
	"sync"
	"testing"
)

func TestNodeKeyStore_SetGetNodePublicKey(t *testing.T) {
	store := NewNodeKeyStore()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	store.SetNodePublicKey("node-1", pub)

	got := store.GetNodePublicKey("node-1")
	if got == nil {
		t.Fatal("expected node-1 to exist")
	}

	if !pub.Equal(got) {
		t.Error("public key mismatch")
	}
}

func TestNodeKeyStore_GetNodePublicKey_NotFound(t *testing.T) {
	store := NewNodeKeyStore()

	got := store.GetNodePublicKey("nonexistent")
	if got != nil {
		t.Error("expected nil for nonexistent node")
	}
}

func TestNodeKeyStore_RemoveNode(t *testing.T) {
	store := NewNodeKeyStore()

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	store.SetNodePublicKey("node-1", pub)
	store.RemoveNode("node-1")

	got := store.GetNodePublicKey("node-1")
	if got != nil {
		t.Error("expected node-1 to be removed")
	}
}

func TestNodeKeyStore_Size(t *testing.T) {
	store := NewNodeKeyStore()

	if store.Size() != 0 {
		t.Error("expected empty store to have size 0")
	}

	pub1, _, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)

	store.SetNodePublicKey("node-1", pub1)
	store.SetNodePublicKey("node-2", pub2)

	if store.Size() != 2 {
		t.Errorf("expected size 2, got %d", store.Size())
	}
}

func TestNodeKeyStore_Clear(t *testing.T) {
	store := NewNodeKeyStore()

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	store.SetNodePublicKey("node-1", pub)
	store.SetNodePublicKey("node-2", pub)

	store.Clear()

	if store.Size() != 0 {
		t.Errorf("expected size 0 after clear, got %d", store.Size())
	}
}

func TestNodeKeyStore_Overwrite(t *testing.T) {
	store := NewNodeKeyStore()

	pub1, _, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)

	store.SetNodePublicKey("node-1", pub1)
	store.SetNodePublicKey("node-1", pub2)

	got := store.GetNodePublicKey("node-1")
	if !pub2.Equal(got) {
		t.Error("expected second key to overwrite first")
	}

	if store.Size() != 1 {
		t.Errorf("expected size 1, got %d", store.Size())
	}
}

func TestNodeKeyStore_Concurrent(t *testing.T) {
	store := NewNodeKeyStore()
	var wg sync.WaitGroup

	// Generate keys
	keys := make([]ed25519.PublicKey, 10)
	for i := range keys {
		keys[i], _, _ = ed25519.GenerateKey(rand.Reader)
	}

	// Concurrent writes
	for i := range 100 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			nodeID := "node-" + string(rune('a'+id%10))
			store.SetNodePublicKey(nodeID, keys[id%10])
		}(i)
	}

	// Concurrent reads
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = store.GetNodePublicKey("node-a")
			_ = store.Size()
		}()
	}

	wg.Wait()

	// Should not panic
	if store.Size() == 0 {
		t.Error("expected some nodes after concurrent operations")
	}
}

func TestNodeKeyStore_ImplementsInterface(t *testing.T) {
	var _ NodePublicKeyProvider = (*NodeKeyStore)(nil)
}
