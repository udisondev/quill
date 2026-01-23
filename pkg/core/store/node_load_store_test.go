package store

import (
	"sync"
	"testing"
)

func TestNodeLoadStore_SetGetNodeLoad(t *testing.T) {
	store := NewNodeLoadStore()

	load := NodeLoad{
		Connections: 100,
		MsgPerSec:   50.5,
		BytesPerSec: 1024,
		CPUPercent:  25,
	}

	store.SetNodeLoad("node-1", load)

	got, ok := store.GetNodeLoad("node-1")
	if !ok {
		t.Fatal("expected node-1 to exist")
	}

	if got != load {
		t.Errorf("got load %+v, want %+v", got, load)
	}
}

func TestNodeLoadStore_GetNodeLoad_NotFound(t *testing.T) {
	store := NewNodeLoadStore()

	_, ok := store.GetNodeLoad("nonexistent")
	if ok {
		t.Error("expected nonexistent node to return false")
	}
}

func TestNodeLoadStore_RemoveNode(t *testing.T) {
	store := NewNodeLoadStore()

	store.SetNodeLoad("node-1", NodeLoad{Connections: 100})
	store.RemoveNode("node-1")

	_, ok := store.GetNodeLoad("node-1")
	if ok {
		t.Error("expected node-1 to be removed")
	}
}

func TestNodeLoadStore_AllLoads(t *testing.T) {
	store := NewNodeLoadStore()

	store.SetNodeLoad("node-1", NodeLoad{Connections: 100})
	store.SetNodeLoad("node-2", NodeLoad{Connections: 200})
	store.SetNodeLoad("node-3", NodeLoad{Connections: 300})

	all := store.AllLoads()

	if len(all) != 3 {
		t.Errorf("expected 3 loads, got %d", len(all))
	}

	if all["node-1"].Connections != 100 {
		t.Errorf("expected node-1 to have 100 connections")
	}
	if all["node-2"].Connections != 200 {
		t.Errorf("expected node-2 to have 200 connections")
	}
}

func TestNodeLoadStore_AllLoads_ReturnsCopy(t *testing.T) {
	store := NewNodeLoadStore()

	store.SetNodeLoad("node-1", NodeLoad{Connections: 100})

	all := store.AllLoads()
	all["node-1"] = NodeLoad{Connections: 999}

	got, _ := store.GetNodeLoad("node-1")
	if got.Connections != 100 {
		t.Error("modifying returned map should not affect store")
	}
}

func TestNodeLoadStore_Count(t *testing.T) {
	store := NewNodeLoadStore()

	if store.Count() != 0 {
		t.Error("expected empty store to have count 0")
	}

	store.SetNodeLoad("node-1", NodeLoad{})
	store.SetNodeLoad("node-2", NodeLoad{})

	if store.Count() != 2 {
		t.Errorf("expected count 2, got %d", store.Count())
	}
}

func TestNodeLoadStore_MinScore(t *testing.T) {
	store := NewNodeLoadStore()

	// Empty store
	if store.MinScore() != 0 {
		t.Error("expected empty store to return 0")
	}

	// Add nodes with different loads
	store.SetNodeLoad("node-1", NodeLoad{
		Connections: 1000,
		MsgPerSec:   100,
		BytesPerSec: 1024,
		CPUPercent:  50,
	})
	store.SetNodeLoad("node-2", NodeLoad{
		Connections: 100, // lower load
		MsgPerSec:   10,
		BytesPerSec: 512,
		CPUPercent:  10,
	})
	store.SetNodeLoad("node-3", NodeLoad{
		Connections: 5000, // higher load
		MsgPerSec:   500,
		BytesPerSec: 5120,
		CPUPercent:  80,
	})

	minScore := store.MinScore()

	// node-2 should have the lowest score
	node2Score := NodeLoad{
		Connections: 100,
		MsgPerSec:   10,
		BytesPerSec: 512,
		CPUPercent:  10,
	}.Score()

	if minScore != node2Score {
		t.Errorf("expected min score %f, got %f", node2Score, minScore)
	}
}

func TestNodeLoadStore_Concurrent(t *testing.T) {
	store := NewNodeLoadStore()
	var wg sync.WaitGroup

	// Concurrent writes
	for i := range 100 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			nodeID := "node-" + string(rune('a'+id%26))
			store.SetNodeLoad(nodeID, NodeLoad{Connections: uint32(id)})
		}(i)
	}

	// Concurrent reads
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = store.AllLoads()
			_ = store.MinScore()
			_ = store.Count()
		}()
	}

	wg.Wait()

	// Should not panic and store should be consistent
	if store.Count() == 0 {
		t.Error("expected some nodes after concurrent operations")
	}
}

func TestNodeLoad_Score(t *testing.T) {
	tests := []struct {
		name     string
		load     NodeLoad
		wantLow  bool // expect score < 0.5
		wantHigh bool // expect score > 0.5
	}{
		{
			name:     "zero load",
			load:     NodeLoad{},
			wantLow:  true,
			wantHigh: false,
		},
		{
			name: "low load",
			load: NodeLoad{
				Connections: 100,
				MsgPerSec:   10,
				BytesPerSec: 512,
				CPUPercent:  10,
			},
			wantLow:  true,
			wantHigh: false,
		},
		{
			name: "high load",
			load: NodeLoad{
				Connections: 8000,
				MsgPerSec:   800,
				BytesPerSec: 8192,
				CPUPercent:  80,
			},
			wantLow:  false,
			wantHigh: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			score := tt.load.Score()

			if tt.wantLow && score >= 0.5 {
				t.Errorf("Score() = %f, expected < 0.5", score)
			}
			if tt.wantHigh && score <= 0.5 {
				t.Errorf("Score() = %f, expected > 0.5", score)
			}

			// Score should be in [0, 1] range
			if score < 0 || score > 1 {
				t.Errorf("Score() = %f, expected in [0, 1]", score)
			}
		})
	}
}
