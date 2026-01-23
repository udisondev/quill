// Package client предоставляет клиентскую логику Quill.
package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/quill-im/quill/pkg/protocol"
)

// Access control errors.
var (
	ErrAccessDenied       = errors.New("access denied")
	ErrAccessDeniedDND    = errors.New("access denied: do not disturb")
	ErrInvalidMode        = errors.New("invalid mode")
	ErrAlreadyInBlacklist = errors.New("already in blacklist")
	ErrAlreadyInWhitelist = errors.New("already in whitelist")
	ErrNotInBlacklist     = errors.New("not in blacklist")
	ErrNotInWhitelist     = errors.New("not in whitelist")
)

// Re-export из protocol для обратной совместимости.
var ErrInvalidPubkeySize = protocol.ErrInvalidPubkeySize

// PubkeySize размер ed25519 public key в байтах.
const PubkeySize = protocol.PubkeySize

// AccessMode определяет режим контроля доступа.
type AccessMode int

const (
	// AccessModeOpen разрешает всех кроме blacklist.
	AccessModeOpen AccessMode = iota

	// AccessModeWhitelistOnly разрешает только из whitelist.
	AccessModeWhitelistOnly

	// AccessModeDoNotDisturb блокирует всех.
	AccessModeDoNotDisturb
)

// String возвращает строковое представление режима.
func (m AccessMode) String() string {
	switch m {
	case AccessModeOpen:
		return "open"
	case AccessModeWhitelistOnly:
		return "whitelist_only"
	case AccessModeDoNotDisturb:
		return "do_not_disturb"
	default:
		return fmt.Sprintf("unknown(%d)", m)
	}
}

// Valid проверяет валидность режима.
func (m AccessMode) Valid() bool {
	return m >= AccessModeOpen && m <= AccessModeDoNotDisturb
}

// AccessDecision результат проверки доступа.
type AccessDecision int

const (
	// AccessDecisionAllow доступ разрешён.
	AccessDecisionAllow AccessDecision = iota

	// AccessDecisionDeny доступ запрещён.
	AccessDecisionDeny

	// AccessDecisionDenyDND доступ запрещён из-за режима DND.
	AccessDecisionDenyDND
)

// String возвращает строковое представление решения.
func (d AccessDecision) String() string {
	switch d {
	case AccessDecisionAllow:
		return "allow"
	case AccessDecisionDeny:
		return "deny"
	case AccessDecisionDenyDND:
		return "deny_dnd"
	default:
		return fmt.Sprintf("unknown(%d)", d)
	}
}

// IsAllowed возвращает true если доступ разрешён.
func (d AccessDecision) IsAllowed() bool {
	return d == AccessDecisionAllow
}

// Pubkey представляет ed25519 public key.
// Type alias для protocol.Pubkey.
type Pubkey = protocol.Pubkey

// PubkeyFromBytes создаёт Pubkey из slice.
var PubkeyFromBytes = protocol.PubkeyFromBytes

// AccessStore интерфейс хранилища для access control.
type AccessStore interface {
	GetMode(ctx context.Context) (AccessMode, error)
	SetMode(ctx context.Context, mode AccessMode) error

	IsBlacklisted(ctx context.Context, pubkey Pubkey) (bool, error)
	AddBlacklist(ctx context.Context, pubkey Pubkey) error
	RemoveBlacklist(ctx context.Context, pubkey Pubkey) error
	ListBlacklist(ctx context.Context) ([]Pubkey, error)

	IsWhitelisted(ctx context.Context, pubkey Pubkey) (bool, error)
	AddWhitelist(ctx context.Context, pubkey Pubkey) error
	RemoveWhitelist(ctx context.Context, pubkey Pubkey) error
	ListWhitelist(ctx context.Context) ([]Pubkey, error)
}

// AccessController управляет контролем доступа.
// Реализует интерфейс AccessChecker для pkg/p2p.
type AccessController struct {
	store AccessStore

	mu   sync.RWMutex
	mode AccessMode

	onBlocked func(pubkey Pubkey)
}

// NewAccessController создаёт новый AccessController.
func NewAccessController(store AccessStore) (*AccessController, error) {
	mode, err := store.GetMode(context.Background())
	if err != nil {
		return nil, fmt.Errorf("get initial mode: %w", err)
	}

	return &AccessController{
		store: store,
		mode:  mode,
	}, nil
}

// SetOnBlocked регистрирует callback для уведомления о блокировке.
func (c *AccessController) SetOnBlocked(fn func(pubkey Pubkey)) {
	c.mu.Lock()
	c.onBlocked = fn
	c.mu.Unlock()
}

// CanConnect реализует pkg/p2p.AccessChecker.
func (c *AccessController) CanConnect(ctx context.Context, pubkey Pubkey) bool {
	return c.Check(ctx, pubkey) == AccessDecisionAllow
}

// Check проверяет доступ для pubkey.
func (c *AccessController) Check(ctx context.Context, pubkey Pubkey) AccessDecision {
	c.mu.RLock()
	mode := c.mode
	c.mu.RUnlock()

	if mode == AccessModeDoNotDisturb {
		return AccessDecisionDenyDND
	}

	blacklisted, err := c.store.IsBlacklisted(ctx, pubkey)
	if err != nil {
		slog.Error("check blacklist", slog.String("error", err.Error()))
		return AccessDecisionDeny
	}
	if blacklisted {
		return AccessDecisionDeny
	}

	if mode == AccessModeWhitelistOnly {
		whitelisted, err := c.store.IsWhitelisted(ctx, pubkey)
		if err != nil {
			slog.Error("check whitelist", slog.String("error", err.Error()))
			return AccessDecisionDeny
		}
		if !whitelisted {
			return AccessDecisionDeny
		}
	}

	return AccessDecisionAllow
}

// Mode возвращает текущий режим.
func (c *AccessController) Mode() AccessMode {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.mode
}

// SetMode устанавливает режим.
func (c *AccessController) SetMode(ctx context.Context, mode AccessMode) error {
	if !mode.Valid() {
		return ErrInvalidMode
	}

	if err := c.store.SetMode(ctx, mode); err != nil {
		return fmt.Errorf("store set mode: %w", err)
	}

	c.mu.Lock()
	c.mode = mode
	c.mu.Unlock()

	slog.Info("access mode changed", slog.String("mode", mode.String()))
	return nil
}

// AddToBlacklist добавляет pubkey в blacklist.
func (c *AccessController) AddToBlacklist(ctx context.Context, pubkey Pubkey) error {
	if err := c.store.AddBlacklist(ctx, pubkey); err != nil {
		return fmt.Errorf("add to blacklist: %w", err)
	}

	slog.Info("added to blacklist", slog.String("pubkey", pubkey.String()))

	c.mu.RLock()
	onBlocked := c.onBlocked
	c.mu.RUnlock()

	if onBlocked != nil {
		onBlocked(pubkey)
	}

	return nil
}

// RemoveFromBlacklist удаляет pubkey из blacklist.
func (c *AccessController) RemoveFromBlacklist(ctx context.Context, pubkey Pubkey) error {
	if err := c.store.RemoveBlacklist(ctx, pubkey); err != nil {
		return fmt.Errorf("remove from blacklist: %w", err)
	}

	slog.Info("removed from blacklist", slog.String("pubkey", pubkey.String()))
	return nil
}

// AddToWhitelist добавляет pubkey в whitelist.
func (c *AccessController) AddToWhitelist(ctx context.Context, pubkey Pubkey) error {
	if err := c.store.AddWhitelist(ctx, pubkey); err != nil {
		return fmt.Errorf("add to whitelist: %w", err)
	}

	slog.Info("added to whitelist", slog.String("pubkey", pubkey.String()))
	return nil
}

// RemoveFromWhitelist удаляет pubkey из whitelist.
func (c *AccessController) RemoveFromWhitelist(ctx context.Context, pubkey Pubkey) error {
	if err := c.store.RemoveWhitelist(ctx, pubkey); err != nil {
		return fmt.Errorf("remove from whitelist: %w", err)
	}

	slog.Info("removed from whitelist", slog.String("pubkey", pubkey.String()))
	return nil
}

// ListBlacklist возвращает все pubkey из blacklist.
func (c *AccessController) ListBlacklist(ctx context.Context) ([]Pubkey, error) {
	return c.store.ListBlacklist(ctx)
}

// ListWhitelist возвращает все pubkey из whitelist.
func (c *AccessController) ListWhitelist(ctx context.Context) ([]Pubkey, error) {
	return c.store.ListWhitelist(ctx)
}
