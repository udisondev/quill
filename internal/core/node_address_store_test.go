package core

import (
	"sync"
	"testing"
)

func TestNodeAddressStore_GetSetRemove(t *testing.T) {
	store := NewNodeAddressStore()

	// Изначально пусто
	if _, ok := store.GetNodeAddress("node1"); ok {
		t.Error("expected empty store")
	}

	// Set и Get
	store.SetNodeAddress("node1", "127.0.0.1:8080")
	addr, ok := store.GetNodeAddress("node1")
	if !ok || addr != "127.0.0.1:8080" {
		t.Errorf("GetNodeAddress() = %v, %v, want 127.0.0.1:8080, true", addr, ok)
	}

	// Перезапись
	store.SetNodeAddress("node1", "127.0.0.1:9090")
	addr, ok = store.GetNodeAddress("node1")
	if !ok || addr != "127.0.0.1:9090" {
		t.Errorf("GetNodeAddress() after overwrite = %v, %v, want 127.0.0.1:9090, true", addr, ok)
	}

	// Remove
	store.RemoveNode("node1")
	if _, ok := store.GetNodeAddress("node1"); ok {
		t.Error("expected node1 to be removed")
	}

	// Remove несуществующего не паникует
	store.RemoveNode("nonexistent")
}

func TestNodeAddressStore_Size(t *testing.T) {
	store := NewNodeAddressStore()

	if store.Size() != 0 {
		t.Errorf("Size() = %d, want 0", store.Size())
	}

	store.SetNodeAddress("node1", "127.0.0.1:8080")
	store.SetNodeAddress("node2", "127.0.0.1:8081")

	if store.Size() != 2 {
		t.Errorf("Size() = %d, want 2", store.Size())
	}

	store.RemoveNode("node1")

	if store.Size() != 1 {
		t.Errorf("Size() after remove = %d, want 1", store.Size())
	}
}

func TestNodeAddressStore_Clear(t *testing.T) {
	store := NewNodeAddressStore()

	store.SetNodeAddress("node1", "127.0.0.1:8080")
	store.SetNodeAddress("node2", "127.0.0.1:8081")
	store.SetNodeAddress("node3", "127.0.0.1:8082")

	store.Clear()

	if store.Size() != 0 {
		t.Errorf("Size() after Clear() = %d, want 0", store.Size())
	}

	if _, ok := store.GetNodeAddress("node1"); ok {
		t.Error("node1 should not exist after Clear()")
	}
}

func TestNodeAddressStore_ConcurrentAccess(t *testing.T) {
	store := NewNodeAddressStore()

	var wg sync.WaitGroup
	const goroutines = 10
	const iterations = 100

	// Горутины для записи
	for i := range goroutines {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range iterations {
				nodeID := "node" + string(rune('A'+id))
				addr := "127.0.0.1:" + string(rune('0'+j%10)) + "000"
				store.SetNodeAddress(nodeID, addr)
			}
		}(i)
	}

	// Горутины для чтения
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				_ = store.Size()
				store.GetNodeAddress("nodeA")
			}
		}()
	}

	// Горутины для удаления
	for i := range goroutines {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range iterations {
				nodeID := "node" + string(rune('A'+id))
				store.RemoveNode(nodeID)
			}
		}(i)
	}

	wg.Wait()
}

func TestNodeAddressStore_ImplementsInterface(t *testing.T) {
	// Compile-time check
	var _ NodeAddressProvider = (*NodeAddressStore)(nil)
}
