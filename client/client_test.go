package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	coreclient "github.com/quill-im/quill/pkg/core/client"
	"github.com/quill-im/quill/pkg/protocol"
)

// testDB создаёт временную SQLite базу данных с миграциями.
func testDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	// Создаём таблицы вручную (в тестах не используем goose).
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS account (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			access_mode INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		INSERT OR IGNORE INTO account (id, access_mode, created_at, updated_at) VALUES (1, 0, 0, 0);

		CREATE TABLE IF NOT EXISTS blacklist (
			pubkey BLOB PRIMARY KEY,
			added_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS whitelist (
			pubkey BLOB PRIMARY KEY,
			added_at INTEGER NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("create tables: %v", err)
	}

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Logf("close db: %v", err)
		}
	})

	return db
}

// testPrivateKey генерирует тестовый ed25519 ключ.
func testPrivateKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return priv
}

func TestNew(t *testing.T) {
	db := testDB(t)
	priv := testPrivateKey(t)

	tests := []struct {
		name    string
		config  Config
		wantErr bool
	}{
		{
			name: "valid config",
			config: Config{
				PrivateKey: priv,
				Nodes: []coreclient.NodeConfig{
					{WebSocketURL: "ws://localhost:8080"},
				},
				DB: db,
			},
			wantErr: false,
		},
		{
			name: "missing private key",
			config: Config{
				Nodes: []coreclient.NodeConfig{
					{WebSocketURL: "ws://localhost:8080"},
				},
				DB: db,
			},
			wantErr: true,
		},
		{
			name: "missing nodes",
			config: Config{
				PrivateKey: priv,
				Nodes:      nil,
				DB:         db,
			},
			wantErr: true,
		},
		{
			name: "missing db",
			config: Config{
				PrivateKey: priv,
				Nodes: []coreclient.NodeConfig{
					{WebSocketURL: "ws://localhost:8080"},
				},
				DB: nil,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := New(tt.config)
			if (err != nil) != tt.wantErr {
				t.Errorf("New() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && client == nil {
				t.Error("New() returned nil client without error")
			}
		})
	}
}

func TestClient_Pubkey(t *testing.T) {
	db := testDB(t)
	priv := testPrivateKey(t)

	client, err := New(Config{
		PrivateKey: priv,
		Nodes: []coreclient.NodeConfig{
			{WebSocketURL: "ws://localhost:8080"},
		},
		DB: db,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	pubkey, err := client.Pubkey()
	if err != nil {
		t.Fatalf("Pubkey() error = %v", err)
	}

	expected, err := protocol.PubkeyFromEd25519(priv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("PubkeyFromEd25519() error = %v", err)
	}

	if pubkey != expected {
		t.Errorf("Pubkey() = %v, want %v", pubkey, expected)
	}
}

func TestClient_NotStarted(t *testing.T) {
	db := testDB(t)
	priv := testPrivateKey(t)

	client, err := New(Config{
		PrivateKey: priv,
		Nodes: []coreclient.NodeConfig{
			{WebSocketURL: "ws://localhost:8080"},
		},
		DB: db,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Client не запущен — методы должны возвращать ошибку.
	ctx := context.Background()
	remotePubkey := protocol.Pubkey{}

	if err := client.Connect(ctx, remotePubkey); err != ErrNotStarted {
		t.Errorf("Connect() error = %v, want %v", err, ErrNotStarted)
	}

	if err := client.Disconnect(remotePubkey); err != ErrNotStarted {
		t.Errorf("Disconnect() error = %v, want %v", err, ErrNotStarted)
	}

	if err := client.Send(remotePubkey, []byte("test")); err != ErrNotStarted {
		t.Errorf("Send() error = %v, want %v", err, ErrNotStarted)
	}

	if client.IsConnected() {
		t.Error("IsConnected() = true, want false")
	}

	peers := client.ConnectedPeers()
	if peers != nil {
		t.Errorf("ConnectedPeers() = %v, want nil", peers)
	}
}

func TestClient_AccessController(t *testing.T) {
	db := testDB(t)
	priv := testPrivateKey(t)

	client, err := New(Config{
		PrivateKey: priv,
		Nodes: []coreclient.NodeConfig{
			{WebSocketURL: "ws://localhost:8080"},
		},
		DB: db,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ac := client.AccessController()
	if ac == nil {
		t.Error("AccessController() returned nil")
	}

	// Проверяем что access controller работает.
	mode := ac.Mode()
	if mode != AccessModeOpen {
		t.Errorf("Mode() = %v, want %v", mode, AccessModeOpen)
	}
}

func TestClient_OnEvent(t *testing.T) {
	db := testDB(t)
	priv := testPrivateKey(t)

	client, err := New(Config{
		PrivateKey: priv,
		Nodes: []coreclient.NodeConfig{
			{WebSocketURL: "ws://localhost:8080"},
		},
		DB: db,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	eventReceived := make(chan Event, 1)
	client.OnEvent(func(e Event) {
		eventReceived <- e
	})

	// Проверяем что callback установлен.
	client.mu.RLock()
	hasCallback := client.onEvent != nil
	client.mu.RUnlock()

	if !hasCallback {
		t.Error("OnEvent() callback not set")
	}
}

func TestClient_StopWithoutStart(t *testing.T) {
	db := testDB(t)
	priv := testPrivateKey(t)

	client, err := New(Config{
		PrivateKey: priv,
		Nodes: []coreclient.NodeConfig{
			{WebSocketURL: "ws://localhost:8080"},
		},
		DB: db,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Stop без Start не должен возвращать ошибку.
	if err := client.Stop(); err != nil {
		t.Errorf("Stop() error = %v, want nil", err)
	}
}

func TestDefaultICEServers(t *testing.T) {
	servers := DefaultICEServers()
	if len(servers) == 0 {
		t.Error("DefaultICEServers() returned empty slice")
	}

	for i, server := range servers {
		if len(server.URLs) == 0 {
			t.Errorf("DefaultICEServers()[%d] has no URLs", i)
		}
	}
}

func TestEventTypes(t *testing.T) {
	// Проверяем что все события реализуют Event интерфейс.
	events := []Event{
		EventIncomingRequest{},
		EventICEProgress{},
		EventConnected{},
		EventDisconnected{},
		EventConnectionTypeChanged{},
		EventError{},
		EventAccessDenied{},
		EventMessageReceived{},
		EventCoreConnected{},
		EventCoreDisconnected{},
	}

	for _, e := range events {
		// Просто проверяем что marker метод существует.
		e.eventMarker()
	}
}

func TestClient_StartWithInvalidNode(t *testing.T) {
	db := testDB(t)
	priv := testPrivateKey(t)

	client, err := New(Config{
		PrivateKey: priv,
		Nodes: []coreclient.NodeConfig{
			{WebSocketURL: "ws://invalid-host-that-does-not-exist:9999"},
		},
		DB: db,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Start должен вернуть ошибку при невозможности подключиться.
	err = client.Start(ctx)
	if err == nil {
		t.Error("Start() expected error for invalid node")
		if stopErr := client.Stop(); stopErr != nil {
			t.Logf("Stop() error: %v", stopErr)
		}
	}
}
