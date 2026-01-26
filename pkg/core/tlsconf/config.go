package tlsconf

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/quill-im/quill/pkg/core/metrics"
)

var (
	// ErrNodeIDMismatch возвращается когда CN сертификата не совпадает с ожидаемым.
	ErrNodeIDMismatch = errors.New("certificate CN does not match expected node ID")
)

// Config содержит пути к сертификатам для node-to-node mTLS.
type Config struct {
	// CertFile — путь к сертификату ноды.
	CertFile string

	// KeyFile — путь к приватному ключу ноды.
	KeyFile string

	// CAFile — путь к Cluster CA.
	CAFile string

	// NodeID — опционально: ожидаемый node-id для валидации.
	// Если задан, CN сертификата должен совпадать с этим значением.
	NodeID string
}

// Option — functional option для конфигурации.
type Option func(*Config)

// WithNodeID устанавливает ожидаемый node-id для валидации.
func WithNodeID(nodeID string) Option {
	return func(c *Config) {
		c.NodeID = nodeID
	}
}

// ProviderOption настраивает NodeProvider.
type ProviderOption func(*NodeProvider)

// WithCertExpiryCollector устанавливает коллектор метрик истечения сертификатов.
func WithCertExpiryCollector(collector *metrics.CertExpiryCollector) ProviderOption {
	return func(p *NodeProvider) {
		p.certExpiry = collector
	}
}

// NodeProvider реализует Provider для node-to-node mTLS.
type NodeProvider struct {
	config Config

	mu         sync.RWMutex
	cert       *tls.Certificate
	caPool     *x509.CertPool
	nodeID     string
	certExpiry *metrics.CertExpiryCollector
}

// NewNodeProvider создаёт новый провайдер TLS конфигураций.
// Загружает сертификаты и валидирует их при создании.
func NewNodeProvider(cfg Config, opts ...Option) (*NodeProvider, error) {
	for _, opt := range opts {
		opt(&cfg)
	}

	p := &NodeProvider{
		config: cfg,
	}

	if err := p.load(); err != nil {
		return nil, err
	}

	slog.Info("node TLS provider initialized",
		slog.String("node_id", p.nodeID),
		slog.String("cert_file", cfg.CertFile),
	)

	return p, nil
}

// NewNodeProviderWithOptions создаёт провайдер с дополнительными опциями.
func NewNodeProviderWithOptions(cfg Config, configOpts []Option, providerOpts ...ProviderOption) (*NodeProvider, error) {
	for _, opt := range configOpts {
		opt(&cfg)
	}

	p := &NodeProvider{
		config: cfg,
	}

	for _, opt := range providerOpts {
		opt(p)
	}

	if err := p.load(); err != nil {
		return nil, err
	}

	slog.Info("node TLS provider initialized",
		slog.String("node_id", p.nodeID),
		slog.String("cert_file", cfg.CertFile),
	)

	return p, nil
}

// load загружает сертификаты с диска.
func (p *NodeProvider) load() error {
	// Загружаем сертификат ноды
	cert, err := tls.LoadX509KeyPair(p.config.CertFile, p.config.KeyFile)
	if err != nil {
		return fmt.Errorf("load node certificate: %w", err)
	}

	// Извлекаем node-id из сертификата
	nodeID, err := ExtractNodeIDFromCert(&cert)
	if err != nil {
		return fmt.Errorf("extract node ID: %w", err)
	}

	// Валидируем node-id если задан в конфиге
	if p.config.NodeID != "" && nodeID != p.config.NodeID {
		return fmt.Errorf("%w: got %q, want %q", ErrNodeIDMismatch, nodeID, p.config.NodeID)
	}

	// Загружаем CA pool
	caPool, err := LoadCAPool(p.config.CAFile)
	if err != nil {
		return fmt.Errorf("load CA pool: %w", err)
	}

	p.mu.Lock()
	p.cert = &cert
	p.caPool = caPool
	p.nodeID = nodeID
	certExpiry := p.certExpiry
	p.mu.Unlock()

	// Обновляем метрики истечения сертификата
	if certExpiry != nil {
		certExpiry.UpdateFromTLS(nodeID, &cert)
	}

	return nil
}

// ServerTLSConfig возвращает конфигурацию для входящих соединений.
// Настраивает:
// - TLS 1.3 минимум
// - RequireAndVerifyClientCert для mutual TLS
// - Кастомную верификацию peer сертификата.
func (p *NodeProvider) ServerTLSConfig() (*tls.Config, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.cert == nil || p.caPool == nil {
		return nil, errors.New("TLS provider not initialized")
	}

	return &tls.Config{
		Certificates:          []tls.Certificate{*p.cert},
		ClientCAs:             p.caPool,
		ClientAuth:            tls.RequireAndVerifyClientCert,
		MinVersion:            tls.VersionTLS13,
		VerifyPeerCertificate: VerifyPeerCertificate(p.caPool),
	}, nil
}

// ClientTLSConfig возвращает конфигурацию для исходящих соединений.
// Настраивает:
// - TLS 1.3 минимум
// - Верификацию сервера через CA pool
// - Кастомную верификацию peer сертификата.
func (p *NodeProvider) ClientTLSConfig() (*tls.Config, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.cert == nil || p.caPool == nil {
		return nil, errors.New("TLS provider not initialized")
	}

	return &tls.Config{
		Certificates:          []tls.Certificate{*p.cert},
		RootCAs:               p.caPool,
		MinVersion:            tls.VersionTLS13,
		VerifyPeerCertificate: VerifyPeerCertificate(p.caPool),
	}, nil
}

// NodeID возвращает идентификатор ноды из CN сертификата.
func (p *NodeProvider) NodeID() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.nodeID
}

// Reload перезагружает сертификаты с диска.
// Используется для ротации сертификатов без перезапуска.
func (p *NodeProvider) Reload() error {
	if err := p.load(); err != nil {
		return fmt.Errorf("reload certificates: %w", err)
	}

	slog.Info("TLS certificates reloaded",
		slog.String("node_id", p.nodeID),
	)

	return nil
}

// SetConfig обновляет конфигурацию (для тестов).
func (p *NodeProvider) SetConfig(cfg Config) {
	p.config = cfg
}

// CertExpiryCollector возвращает коллектор метрик истечения сертификатов.
// Возвращает nil если коллектор не установлен.
func (p *NodeProvider) CertExpiryCollector() *metrics.CertExpiryCollector {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.certExpiry
}

// SetCertExpiryCollector устанавливает коллектор метрик.
// Полезно для установки после создания провайдера.
func (p *NodeProvider) SetCertExpiryCollector(collector *metrics.CertExpiryCollector) {
	p.mu.Lock()
	p.certExpiry = collector
	cert := p.cert
	nodeID := p.nodeID
	p.mu.Unlock()

	if cert != nil && collector != nil {
		collector.UpdateFromTLS(nodeID, cert)
	}
}

// Compile-time проверка реализации интерфейса.
var _ Provider = (*NodeProvider)(nil)
