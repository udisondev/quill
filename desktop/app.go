// Package desktop provides the Wails desktop application.
package desktop

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/quill-im/quill/client"
	coreclient "github.com/quill-im/quill/pkg/core/client"

	"github.com/quill-im/quill/desktop/keystore"
	"github.com/quill-im/quill/desktop/storage"
)

// App is the main desktop application struct.
// It manages the lifecycle of all components and provides Wails bindings.
type App struct {
	config Config

	mu         sync.RWMutex
	ctx        context.Context
	cancel     context.CancelFunc
	db         *sql.DB
	privateKey ed25519.PrivateKey
	client     *client.Client
	started    bool
}

// Config contains application configuration.
type Config struct {
	// KeyPath is the path to the identity key file.
	// If empty, keystore.DefaultPath() is used.
	KeyPath string

	// KeyPassphrase is the optional passphrase for the identity key.
	KeyPassphrase string

	// DBPath is the path to the SQLite database.
	// If empty, storage.DefaultPath() is used.
	DBPath string

	// Nodes is the list of core nodes to connect to.
	Nodes []coreclient.NodeConfig
}

// DefaultConfig returns a Config with default values.
func DefaultConfig() Config {
	return Config{
		Nodes: []coreclient.NodeConfig{
			// Default public nodes (to be configured).
		},
	}
}

// NewApp creates a new App instance.
func NewApp(config Config) *App {
	return &App{
		config: config,
	}
}

// OnStartup is called by Wails when the application starts.
// It initializes the database, loads the identity key, and starts the client.
func (a *App) OnStartup(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.started {
		return errors.New("app already started")
	}

	a.ctx, a.cancel = context.WithCancel(ctx)

	// Open database.
	db, err := storage.Open(storage.Config{Path: a.config.DBPath})
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	a.db = db

	slog.Info("database opened")

	// Load or create identity key.
	keyPath := a.config.KeyPath
	if keyPath == "" {
		keyPath, err = keystore.DefaultPath()
		if err != nil {
			if closeErr := a.db.Close(); closeErr != nil {
				slog.Error("close database after keystore error",
					slog.String("error", closeErr.Error()),
				)
			}
			return fmt.Errorf("get default key path: %w", err)
		}
	}

	privateKey, created, err := keystore.LoadOrCreate(keyPath, a.config.KeyPassphrase)
	if err != nil {
		if closeErr := a.db.Close(); closeErr != nil {
			slog.Error("close database after keystore error",
				slog.String("error", closeErr.Error()),
			)
		}
		return fmt.Errorf("load identity key: %w", err)
	}
	a.privateKey = privateKey

	if created {
		slog.Info("created new identity key")
	} else {
		slog.Info("loaded existing identity key")
	}

	// Create client if nodes are configured.
	if len(a.config.Nodes) > 0 {
		clientConfig := client.Config{
			PrivateKey: a.privateKey,
			Nodes:      a.config.Nodes,
			DB:         a.db,
		}

		c, err := client.New(clientConfig)
		if err != nil {
			if closeErr := a.db.Close(); closeErr != nil {
				slog.Error("close database after client error",
					slog.String("error", closeErr.Error()),
				)
			}
			return fmt.Errorf("create client: %w", err)
		}
		a.client = c

		// Start client.
		if err := a.client.Start(a.ctx); err != nil {
			if closeErr := a.db.Close(); closeErr != nil {
				slog.Error("close database after client start error",
					slog.String("error", closeErr.Error()),
				)
			}
			return fmt.Errorf("start client: %w", err)
		}

		slog.Info("client started")
	} else {
		slog.Warn("no core nodes configured, running in offline mode")
	}

	a.started = true
	slog.Info("app started")

	return nil
}

// OnShutdown is called by Wails when the application is closing.
// It gracefully stops the client and closes the database.
func (a *App) OnShutdown(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.started {
		return nil
	}

	var errs []error

	// Cancel context to signal shutdown.
	if a.cancel != nil {
		a.cancel()
	}

	// Stop client.
	if a.client != nil {
		if err := a.client.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("stop client: %w", err))
		}
		slog.Info("client stopped")
	}

	// Close database.
	if a.db != nil {
		if err := a.db.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close database: %w", err))
		}
		slog.Info("database closed")
	}

	a.started = false
	slog.Info("app shutdown complete")

	return errors.Join(errs...)
}

// IsStarted returns true if the app has been started.
func (a *App) IsStarted() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.started
}

// DB returns the database connection.
// Returns nil if the app has not been started.
func (a *App) DB() *sql.DB {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.db
}

// Client returns the Quill client.
// Returns nil if the app has not been started or no nodes are configured.
func (a *App) Client() *client.Client {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.client
}

// Pubkey returns the public key of the identity.
// Returns error if the app has not been started.
func (a *App) Pubkey() (ed25519.PublicKey, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if a.privateKey == nil {
		return nil, errors.New("app not started")
	}

	return a.privateKey.Public().(ed25519.PublicKey), nil
}
