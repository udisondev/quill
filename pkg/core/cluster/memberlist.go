package cluster

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/memberlist"

	"github.com/quill-im/quill/pkg/core/ratelimit"
	"github.com/quill-im/quill/pkg/core/store"
)

// MemberlistCluster управляет членством в кластере через memberlist.
// Инкапсулирует создание memberlist.Memberlist и все необходимые delegate'ы.
type MemberlistCluster struct {
	mu sync.RWMutex

	config   MemberlistClusterConfig
	list     *memberlist.Memberlist
	delegate *GossipDelegate
	events   *GossipEventDelegate

	// Зависимости (создаются внутри или передаются)
	connMap      *store.ConnMap
	keyStore     *store.NodeKeyStore
	addressStore *store.NodeAddressStore
	loadStore    *store.NodeLoadStore
	limiter      *ratelimit.ConnEventLimiter

	shutdown bool
}

// MemberlistClusterConfig содержит настройки кластера.
type MemberlistClusterConfig struct {
	// NodeID — уникальный идентификатор ноды в кластере.
	NodeID string

	// BindAddr — адрес для bind (gossip протокол).
	BindAddr string

	// BindPort — порт для gossip (UDP и TCP).
	BindPort int

	// AdvertiseAddr — адрес для анонса другим нодам (может отличаться от BindAddr).
	// Если пустой, используется BindAddr.
	AdvertiseAddr string

	// AdvertisePort — порт для анонса. Если 0, используется BindPort.
	AdvertisePort int

	// QUICHost — IP для QUIC соединений клиентов (для NodeMeta).
	QUICHost string

	// QUICPort — порт для QUIC соединений клиентов (для NodeMeta).
	QUICPort uint16

	// PrivateKey — ed25519 приватный ключ для подписи ConnEvent.
	PrivateKey ed25519.PrivateKey

	// EncryptionKeys — ключи шифрования gossip (AES-256-GCM).
	// Первый ключ — primary, остальные — secondary (для ротации).
	EncryptionKeys [][]byte

	// SecretKey — ключ для symmetric encryption (gossip messages).
	// Если nil, шифрование не используется.
	SecretKey []byte

	// LoadProvider — провайдер метрик нагрузки для NodeMeta.
	// Может быть nil — тогда нагрузка в NodeMeta будет нулевой.
	LoadProvider LoadProvider

	// JoinRetryInterval — интервал между попытками join.
	// Default: 5 секунд.
	JoinRetryInterval time.Duration

	// JoinRetryMax — максимум попыток join.
	// Default: 3.
	JoinRetryMax int

	// ProbeInterval — интервал probing для failure detection.
	// Default: 1 секунда (memberlist default).
	ProbeInterval time.Duration

	// ProbeTimeout — таймаут ожидания ack.
	// Default: 500ms (memberlist default).
	ProbeTimeout time.Duration

	// GossipInterval — интервал отправки gossip сообщений.
	// Default: 200ms (memberlist default).
	GossipInterval time.Duration

	// GossipNodes — количество нод для gossip на каждом интервале.
	// Default: 3.
	GossipNodes int

	// SuspicionMult — множитель для suspicion timeout.
	// Default: 4 (memberlist default).
	SuspicionMult int

	// TCPTimeout — таймаут для TCP соединений (push/pull).
	// Default: 10 секунд.
	TCPTimeout time.Duration

	// ConnMap — внешний ConnMap. Если nil, создаётся внутри.
	ConnMap *store.ConnMap

	// KeyStore — внешний NodeKeyStore. Если nil, создаётся внутри.
	KeyStore *store.NodeKeyStore

	// AddressStore — внешний NodeAddressStore. Если nil, создаётся внутри.
	AddressStore *store.NodeAddressStore

	// Limiter — внешний ConnEventLimiter. Если nil, создаётся внутри.
	Limiter *ratelimit.ConnEventLimiter

	// LoadStore — внешний NodeLoadStore для хранения нагрузки нод.
	// Если nil, создаётся внутри.
	LoadStore *store.NodeLoadStore
}

// MemberlistClusterOption — functional option для MemberlistCluster.
type MemberlistClusterOption func(*MemberlistClusterConfig)

// WithLoadProvider устанавливает провайдер нагрузки.
func WithLoadProvider(lp LoadProvider) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.LoadProvider = lp
	}
}

// WithConnMap устанавливает внешний ConnMap.
func WithConnMap(cm *store.ConnMap) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.ConnMap = cm
	}
}

// WithKeyStore устанавливает внешний NodeKeyStore.
func WithKeyStore(ks *store.NodeKeyStore) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.KeyStore = ks
	}
}

// WithAddressStore устанавливает внешний NodeAddressStore.
func WithAddressStore(as *store.NodeAddressStore) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.AddressStore = as
	}
}

// WithLimiter устанавливает внешний ConnEventLimiter.
func WithLimiter(l *ratelimit.ConnEventLimiter) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.Limiter = l
	}
}

// WithLoadStore устанавливает внешний NodeLoadStore.
func WithLoadStore(ls *store.NodeLoadStore) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.LoadStore = ls
	}
}

// WithProbeInterval устанавливает интервал probing.
func WithProbeInterval(d time.Duration) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.ProbeInterval = d
	}
}

// WithGossipInterval устанавливает интервал gossip.
func WithGossipInterval(d time.Duration) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.GossipInterval = d
	}
}

// WithJoinRetry устанавливает параметры retry для join.
func WithJoinRetry(interval time.Duration, maxRetries int) MemberlistClusterOption {
	return func(c *MemberlistClusterConfig) {
		c.JoinRetryInterval = interval
		c.JoinRetryMax = maxRetries
	}
}

// NewMemberlistCluster создаёт новый экземпляр кластера.
// Не запускает memberlist — для этого нужно вызвать Create().
func NewMemberlistCluster(config MemberlistClusterConfig, opts ...MemberlistClusterOption) (*MemberlistCluster, error) {
	// Применяем опции
	for _, opt := range opts {
		opt(&config)
	}

	// Валидация
	if err := validateClusterConfig(&config); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	// Применяем defaults
	applyClusterDefaults(&config)

	// Создаём или используем переданные зависимости
	connMap := config.ConnMap
	if connMap == nil {
		connMap = store.NewConnMap()
	}

	keyStore := config.KeyStore
	if keyStore == nil {
		keyStore = store.NewNodeKeyStore()
	}

	addressStore := config.AddressStore
	if addressStore == nil {
		addressStore = store.NewNodeAddressStore()
	}

	limiter := config.Limiter
	if limiter == nil {
		limiter = ratelimit.NewDefaultConnEventLimiter()
	}

	loadStore := config.LoadStore
	if loadStore == nil {
		loadStore = store.NewNodeLoadStore()
	}

	return &MemberlistCluster{
		config:       config,
		connMap:      connMap,
		keyStore:     keyStore,
		addressStore: addressStore,
		loadStore:    loadStore,
		limiter:      limiter,
	}, nil
}

// validateClusterConfig проверяет обязательные поля конфигурации.
func validateClusterConfig(c *MemberlistClusterConfig) error {
	if c.NodeID == "" {
		return ErrEmptyNodeID
	}
	if c.BindAddr == "" {
		return ErrEmptyBindAddr
	}
	if c.BindPort <= 0 {
		return ErrInvalidBindPort
	}
	if c.PrivateKey == nil {
		return ErrNilPrivateKey
	}
	return nil
}

// applyClusterDefaults устанавливает значения по умолчанию.
func applyClusterDefaults(c *MemberlistClusterConfig) {
	if c.AdvertiseAddr == "" {
		c.AdvertiseAddr = c.BindAddr
	}
	if c.AdvertisePort == 0 {
		c.AdvertisePort = c.BindPort
	}
	if c.JoinRetryInterval == 0 {
		c.JoinRetryInterval = 5 * time.Second
	}
	if c.JoinRetryMax == 0 {
		c.JoinRetryMax = 3
	}
	if c.TCPTimeout == 0 {
		c.TCPTimeout = 10 * time.Second
	}
}

// Create создаёт и запускает memberlist кластер.
// Если кластер уже запущен, возвращает ErrClusterAlreadyStarted.
func (mc *MemberlistCluster) Create() error {
	mc.mu.Lock()
	defer mc.mu.Unlock()

	if mc.shutdown {
		return ErrClusterShutdown
	}

	if mc.list != nil {
		return ErrClusterAlreadyStarted
	}

	mlConfig := mc.buildMemberlistConfig()

	list, err := memberlist.Create(mlConfig)
	if err != nil {
		return fmt.Errorf("create memberlist: %w", err)
	}

	mc.list = list

	slog.Info("memberlist cluster created",
		slog.String("node_id", mc.config.NodeID),
		slog.String("bind", fmt.Sprintf("%s:%d", mc.config.BindAddr, mc.config.BindPort)),
		slog.String("advertise", fmt.Sprintf("%s:%d", mc.config.AdvertiseAddr, mc.config.AdvertisePort)),
	)

	return nil
}

// buildMemberlistConfig строит memberlist.Config из нашей конфигурации.
func (mc *MemberlistCluster) buildMemberlistConfig() *memberlist.Config {
	// Создаём delegate'ы
	mc.delegate = NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     mc.config.NodeID,
			PrivateKey: mc.config.PrivateKey,
			QUICHost:   mc.config.QUICHost,
			QUICPort:   mc.config.QUICPort,
		},
		mc.connMap,
		mc.limiter,
		mc.keyStore,
		mc.config.LoadProvider,
	)

	mc.events = NewGossipEventDelegate(mc.connMap, mc.keyStore, mc.addressStore, mc.loadStore)

	// Базовая конфигурация от memberlist
	mlConfig := memberlist.DefaultLANConfig()
	mlConfig.Name = mc.config.NodeID
	mlConfig.BindAddr = mc.config.BindAddr
	mlConfig.BindPort = mc.config.BindPort
	mlConfig.AdvertiseAddr = mc.config.AdvertiseAddr
	mlConfig.AdvertisePort = mc.config.AdvertisePort

	// Delegate'ы
	mlConfig.Delegate = mc.delegate
	mlConfig.Events = mc.events

	// Шифрование
	if len(mc.config.EncryptionKeys) > 0 {
		mlConfig.SecretKey = mc.config.EncryptionKeys[0]
	}

	// Настройки таймаутов
	if mc.config.ProbeInterval > 0 {
		mlConfig.ProbeInterval = mc.config.ProbeInterval
	}
	if mc.config.ProbeTimeout > 0 {
		mlConfig.ProbeTimeout = mc.config.ProbeTimeout
	}
	if mc.config.GossipInterval > 0 {
		mlConfig.GossipInterval = mc.config.GossipInterval
	}
	if mc.config.GossipNodes > 0 {
		mlConfig.GossipNodes = mc.config.GossipNodes
	}
	if mc.config.SuspicionMult > 0 {
		mlConfig.SuspicionMult = mc.config.SuspicionMult
	}
	if mc.config.TCPTimeout > 0 {
		mlConfig.TCPTimeout = mc.config.TCPTimeout
	}

	// Отключаем логирование memberlist (используем slog)
	// Logger = nil недостаточно — memberlist создаст default logger
	// LogOutput = io.Discard полностью подавляет вывод
	mlConfig.Logger = nil
	mlConfig.LogOutput = io.Discard

	return mlConfig
}

// Join присоединяется к существующему кластеру через seed ноды.
// Выполняет retry согласно конфигурации.
// Возвращает количество нод, с которыми удалось связаться.
func (mc *MemberlistCluster) Join(ctx context.Context, seeds []string) (int, error) {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	if mc.shutdown {
		return 0, ErrClusterShutdown
	}

	if mc.list == nil {
		return 0, ErrClusterNotStarted
	}

	if len(seeds) == 0 {
		return 0, ErrNoSeedNodes
	}

	// Фильтруем себя из списка seeds
	filteredSeeds := make([]string, 0, len(seeds))
	selfAddr := net.JoinHostPort(mc.config.AdvertiseAddr, fmt.Sprintf("%d", mc.config.AdvertisePort))

	for _, seed := range seeds {
		if seed != selfAddr && seed != mc.config.NodeID {
			filteredSeeds = append(filteredSeeds, seed)
		}
	}

	if len(filteredSeeds) == 0 {
		slog.Info("no external seeds, running as single node",
			slog.String("node_id", mc.config.NodeID),
		)
		return 0, nil
	}

	var lastErr error
	for attempt := 1; attempt <= mc.config.JoinRetryMax; attempt++ {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		default:
		}

		n, err := mc.list.Join(filteredSeeds)
		if err == nil && n > 0 {
			slog.Info("joined cluster",
				slog.String("node_id", mc.config.NodeID),
				slog.Int("contacted", n),
				slog.Int("attempt", attempt),
			)
			return n, nil
		}

		lastErr = err
		slog.Warn("join attempt failed",
			slog.String("node_id", mc.config.NodeID),
			slog.Int("attempt", attempt),
			slog.Int("max_attempts", mc.config.JoinRetryMax),
			slog.String("error", err.Error()),
		)

		if attempt < mc.config.JoinRetryMax {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(mc.config.JoinRetryInterval):
			}
		}
	}

	return 0, fmt.Errorf("%w: %v", ErrJoinFailed, lastErr)
}

// Leave gracefully покидает кластер.
// timeout — время ожидания распространения leave через gossip.
func (mc *MemberlistCluster) Leave(timeout time.Duration) error {
	mc.mu.Lock()
	defer mc.mu.Unlock()

	if mc.shutdown {
		return ErrClusterShutdown
	}

	if mc.list == nil {
		return ErrClusterNotStarted
	}

	slog.Info("leaving cluster",
		slog.String("node_id", mc.config.NodeID),
		slog.Duration("timeout", timeout),
	)

	if err := mc.list.Leave(timeout); err != nil {
		return fmt.Errorf("leave cluster: %w", err)
	}

	return nil
}

// Shutdown останавливает memberlist и освобождает ресурсы.
// После вызова кластер нельзя использовать повторно.
func (mc *MemberlistCluster) Shutdown() error {
	mc.mu.Lock()
	defer mc.mu.Unlock()

	if mc.shutdown {
		return nil
	}

	mc.shutdown = true

	if mc.list == nil {
		return nil
	}

	slog.Info("shutting down cluster",
		slog.String("node_id", mc.config.NodeID),
	)

	if err := mc.list.Shutdown(); err != nil {
		return fmt.Errorf("shutdown memberlist: %w", err)
	}

	mc.list = nil
	return nil
}

// Members возвращает список всех членов кластера.
func (mc *MemberlistCluster) Members() []*memberlist.Node {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	if mc.list == nil {
		return nil
	}

	return mc.list.Members()
}

// NumMembers возвращает количество членов кластера.
func (mc *MemberlistCluster) NumMembers() int {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	if mc.list == nil {
		return 0
	}

	return mc.list.NumMembers()
}

// LocalNode возвращает информацию о локальной ноде.
func (mc *MemberlistCluster) LocalNode() *memberlist.Node {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	if mc.list == nil {
		return nil
	}

	return mc.list.LocalNode()
}

// HealthScore возвращает health score ноды (0 = healthy, higher = worse).
func (mc *MemberlistCluster) HealthScore() int {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	if mc.list == nil {
		return -1
	}

	return mc.list.GetHealthScore()
}

// SendToNode отправляет сообщение конкретной ноде (reliable).
func (mc *MemberlistCluster) SendToNode(node *memberlist.Node, msg []byte) error {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	if mc.shutdown {
		return ErrClusterShutdown
	}

	if mc.list == nil {
		return ErrClusterNotStarted
	}

	return mc.list.SendReliable(node, msg)
}

// SendBestEffort отправляет сообщение ноде без гарантии доставки (UDP).
func (mc *MemberlistCluster) SendBestEffort(node *memberlist.Node, msg []byte) error {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	if mc.shutdown {
		return ErrClusterShutdown
	}

	if mc.list == nil {
		return ErrClusterNotStarted
	}

	return mc.list.SendBestEffort(node, msg)
}

// ConnMap возвращает ConnMap кластера.
func (mc *MemberlistCluster) ConnMap() *store.ConnMap {
	return mc.connMap
}

// KeyStore возвращает NodeKeyStore кластера.
func (mc *MemberlistCluster) KeyStore() *store.NodeKeyStore {
	return mc.keyStore
}

// AddressStore возвращает NodeAddressStore кластера.
func (mc *MemberlistCluster) AddressStore() *store.NodeAddressStore {
	return mc.addressStore
}

// LoadStore возвращает NodeLoadStore кластера.
func (mc *MemberlistCluster) LoadStore() *store.NodeLoadStore {
	return mc.loadStore
}

// Delegate возвращает GossipDelegate для broadcast событий.
func (mc *MemberlistCluster) Delegate() *GossipDelegate {
	return mc.delegate
}

// NodeID возвращает идентификатор ноды.
func (mc *MemberlistCluster) NodeID() string {
	return mc.config.NodeID
}

// IsRunning проверяет запущен ли кластер.
func (mc *MemberlistCluster) IsRunning() bool {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	return mc.list != nil && !mc.shutdown
}

// Memberlist возвращает внутренний memberlist.Memberlist.
// Используется для создания MemberlistMetaUpdater.
func (mc *MemberlistCluster) Memberlist() *memberlist.Memberlist {
	mc.mu.RLock()
	defer mc.mu.RUnlock()
	return mc.list
}
