# ADR-0004: Компоненты интеграции Directed Routing

## Статус
Proposed (revision 2)

## Контекст

ADR-0003 определил архитектуру Directed Routing: каждая нода знает расположение всех клиентов через gossip ConnMap, и сообщения идут напрямую к нужной ноде.

Для завершения интеграции Directed Routing (задача bd-3r2) необходимо реализовать 4 компонента:

1. **NodeSender** — отправка NodeEnvelope между нодами через QUIC
2. **LocalDeliverer + ClientConnections** — доставка сообщений локальным клиентам
3. **Memberlist Init** — инициализация кластера с нашими delegates
4. **NodeMeta в Gossip** — метаданные ноды (pubkey, address, load)

Текущее состояние:
- `Router` реализован, использует интерфейсы `NodeSender` и `LocalDeliverer`
- `GossipDelegate` реализован с `BroadcastConnect/BroadcastDisconnect`
- `GossipEventDelegate` реализован с TODO для обработки NodeMeta
- `NodeKeyStore` реализован для хранения ed25519 ключей нод

Согласованные решения (от заказчика):
| Вопрос | Решение |
|--------|---------|
| NodeSender: пул соединений | Одно соединение на ноду, QUIC мультиплексирует streams |
| LocalDeliverer: множественные устройства | Доставлять на все устройства клиента |
| Очередь для офлайн клиентов | Нет, ядро stateless |
| Memberlist bootstrap | Static list адресов в конфиге |
| Node info в gossip | ID + ed25519 pubkey + address + load |
| Обновление Load | При изменении >10%, экономит gossip трафик |

---

## Решение 1: NodeSender

### Описание

`QuicNodeSender` реализует интерфейс `NodeSender` для node-to-node коммуникации через QUIC.

### Структура

```go
// internal/core/node_sender.go

// NodeSenderConfig содержит настройки NodeSender.
type NodeSenderConfig struct {
    DialTimeout          time.Duration // default: 5s
    RequestTimeout       time.Duration // default: 5s
    MaxReconnectAttempts int           // default: 5
    ReconnectBackoff     time.Duration // default: 100ms
    MaxReconnectBackoff  time.Duration // default: 5s
}

// NodeConnection представляет соединение с удалённой нодой.
type NodeConnection struct {
    nodeID  string
    addr    string
    conn    quic.Connection

    mu      sync.RWMutex
    state   NodeConnectionState
    backoff time.Duration
}

type NodeConnectionState int
const (
    NodeConnectionDisconnected NodeConnectionState = iota
    NodeConnectionConnecting
    NodeConnectionConnected
    NodeConnectionUnhealthy  // после 5 неудачных попыток
)

// QuicNodeSender реализует NodeSender через QUIC.
type QuicNodeSender struct {
    config      NodeSenderConfig
    tlsProvider TLSProvider
    quicConfig  *quic.Config
    nodeStore   NodeAddressProvider

    mu    sync.RWMutex
    conns map[string]*NodeConnection

    ctx    context.Context
    cancel context.CancelFunc
}

// NodeAddressProvider предоставляет адреса нод.
type NodeAddressProvider interface {
    GetNodeAddress(nodeID string) (addr string, ok bool)
}
```

### Алгоритм SendToNode

```
1. Получить/создать соединение (lazy connect)
2. Открыть stream для запроса
3. Отправить NodeEnvelope (length-prefixed protobuf)
4. Прочитать NodeEnvelopeResponse
5. При ошибке — пометить соединение failed, вернуть ошибку
```

### Reconnect стратегия

- **Exponential backoff**: 100ms → 200ms → 400ms → 800ms → 1.6s → 3.2s → 5s (cap)
- **Jitter**: ±20% к каждому backoff интервалу для предотвращения thundering herd
- **Max attempts per cycle**: 5
- После 5 неудач — состояние `NodeConnectionUnhealthy` на 30 сек
- Background goroutine для reconnect (не блокирует SendToNode)

```go
// nextBackoff возвращает следующий backoff с jitter ±20%.
func (c *NodeConnection) nextBackoff() time.Duration {
    base := c.backoff
    jitter := time.Duration(rand.Int63n(int64(base)*40/100)) - base*20/100
    return base + jitter
}
```

### Обоснование

- **Lazy connect**: избегает N*(N-1) соединений при старте кластера
- **Одно соединение на ноду**: QUIC мультиплексирует до 256 streams
- **mTLS**: согласно ADR-0003 Решение 7

---

## Решение 2: LocalDeliverer + ClientConnections

### Описание

`ClientLocalDeliverer` реализует интерфейс `LocalDeliverer`. Использует `ClientConnectionStore` для хранения соединений клиентов.

### Структуры

```go
// internal/core/client_connection.go

// ClientConnection представляет authenticated соединение с клиентом.
type ClientConnection struct {
    pubkey     Pubkey
    conn       quic.Connection
    remoteAddr net.Addr
    createdAt  time.Time

    mu         sync.Mutex
    pushStream quic.Stream  // lazy-initialized для push
    lastActive time.Time
    closed     bool
}

// Send отправляет Envelope клиенту через dedicated push stream.
func (c *ClientConnection) Send(ctx context.Context, env *pb.Envelope) error
```

```go
// internal/core/client_connections.go

// ClientConnectionStore хранит все клиентские соединения.
type ClientConnectionStore struct {
    mu    sync.RWMutex
    conns map[Pubkey][]*ClientConnection

    gossipDelegate *GossipDelegate
}

// Register регистрирует соединение.
// Вызывает BroadcastConnect если первое соединение для pubkey.
func (s *ClientConnectionStore) Register(conn *ClientConnection) error

// Unregister удаляет соединение.
// Вызывает BroadcastDisconnect если последнее соединение для pubkey.
func (s *ClientConnectionStore) Unregister(conn *ClientConnection) error

// Get возвращает все соединения для pubkey.
func (s *ClientConnectionStore) Get(pubkey Pubkey) []*ClientConnection
```

```go
// ClientLocalDeliverer реализует LocalDeliverer.
type ClientLocalDeliverer struct {
    store *ClientConnectionStore
}

// DeliverLocal доставляет envelope ВСЕМ устройствам клиента.
func (d *ClientLocalDeliverer) DeliverLocal(ctx context.Context, env *pb.Envelope) (bool, error) {
    conns := d.store.Get(toPubkey)
    if len(conns) == 0 {
        return false, nil
    }

    // Доставляем на ВСЕ устройства
    for _, conn := range conns {
        conn.Send(ctx, env)  // ошибки логируем, не прерываем
    }

    return true, nil
}
```

### Сценарии

| Сценарий | Результат |
|----------|-----------|
| Клиент подключён на 1 устройстве | Доставить, (true, nil) |
| Клиент подключён на 3 устройствах | Доставить на все 3, (true, nil) |
| Клиент не подключён | (false, nil) |
| 1 из 3 устройств offline | Доставить на 2, логировать ошибку, (true, nil) |
| Все устройства offline | (false, error) |

### Lock Ordering

**ВАЖНО:** Соблюдать порядок блокировок для предотвращения deadlock:

1. `ClientConnectionStore.mu` (RWMutex на map)
2. `ClientConnection.mu` (Mutex на отдельном соединении)

**ЗАПРЕЩЕНО:**
- Вызывать `Register`/`Unregister` внутри `Get()` или под его блокировкой
- Держать `ClientConnection.mu` при вызове методов `ClientConnectionStore`

### Обоснование

- **Доставка на все устройства**: клиент дедуплицирует по nonce
- **Без очереди**: ядро stateless согласно требованиям
- **Thread-safe**: RWMutex на map, Mutex на каждом connection

---

## Решение 3: Memberlist Init

### Описание

`Cluster` управляет членством в кластере через memberlist.

### Структура

```go
// internal/core/cluster.go

// ClusterConfig содержит настройки кластера.
type ClusterConfig struct {
    NodeID        string
    BindAddr      string
    BindPort      int
    Seeds         []string           // bootstrap ноды
    EncryptionKey EncryptionKey      // 32 bytes для AES-256-GCM
    PrivateKey    ed25519.PrivateKey // для подписи ConnEvent
    QUICAddr      string             // host:port для NodeMeta
}

// Cluster управляет членством в кластере.
type Cluster struct {
    config         ClusterConfig
    memberlist     *memberlist.Memberlist

    connMap        *ConnMap
    keyStore       *NodeKeyStore
    addressStore   *NodeAddressStore
    gossipDelegate *GossipDelegate
    eventDelegate  *GossipEventDelegate
    loadTracker    *LoadTracker
}
```

### Инициализация

```go
func NewCluster(config ClusterConfig) (*Cluster, error) {
    // 1. Создаём зависимости
    connMap := NewConnMap()
    keyStore := NewNodeKeyStore()
    addressStore := NewNodeAddressStore()
    limiter := NewConnEventLimiter()

    // 2. Добавляем свой ключ в keyStore
    publicKey := config.PrivateKey.Public().(ed25519.PublicKey)
    keyStore.SetNodePublicKey(config.NodeID, publicKey)

    // 3. Создаём delegates
    gossipDelegate := NewGossipDelegate(...)
    eventDelegate := NewGossipEventDelegate(connMap, keyStore, addressStore)

    // 4. Конфигурируем memberlist
    mlConfig := memberlist.DefaultLANConfig()
    mlConfig.Name = config.NodeID
    mlConfig.BindAddr = config.BindAddr
    mlConfig.BindPort = config.BindPort
    mlConfig.Delegate = gossipDelegate
    mlConfig.Events = eventDelegate

    // 5. Включаем шифрование
    if !config.EncryptionKey.IsZero() {
        mlConfig.SecretKey = config.EncryptionKey[:]
    }

    // 6. Создаём и join
    ml, err := memberlist.Create(mlConfig)
    if len(config.Seeds) > 0 {
        ml.Join(config.Seeds)
    }

    return cluster, nil
}
```

### Graceful Shutdown

```go
func (c *Cluster) Shutdown() error {
    // 1. Сообщаем кластеру что уходим (5 сек timeout)
    c.memberlist.Leave(5 * time.Second)

    // 2. Закрываем memberlist
    return c.memberlist.Shutdown()
}
```

### Сценарии

| Сценарий | Результат |
|----------|-----------|
| Первая нода | Create без Join |
| Присоединение | Join() к seeds |
| Graceful shutdown | Leave() → NotifyLeave на других нодах |
| Ungraceful (crash) | Suspicion timeout → NotifyLeave |
| Все seeds недоступны | Retry с backoff (memberlist internal) |

---

## Решение 4: NodeMeta в Gossip

### Формат

**Compact binary, 65 bytes:**

| Field | Offset | Size | Description |
|-------|--------|------|-------------|
| Version | 0 | 1 | Protocol version (0x01) |
| Pubkey | 1 | 32 | ed25519 public key ноды |
| Port | 33 | 2 | QUIC port (big-endian) |
| IPVersion | 35 | 1 | 4 = IPv4, 6 = IPv6 |
| IP | 36 | 16 | IP address (IPv4-mapped для IPv4) |
| Connections | 52 | 4 | Количество подключений (uint32) |
| MsgPerSec | 56 | 4 | Сообщений/сек * 100 (uint32) |
| BytesPerSec | 60 | 4 | KB/sec (uint32) |
| CPUPercent | 64 | 1 | CPU% (0-100) |

### Структуры

```go
// internal/core/node_meta.go

const (
    NodeMetaVersion = 0x01
    NodeMetaSize    = 65
)

type NodeMeta struct {
    Version     uint8
    Pubkey      [32]byte
    Port        uint16
    IPVersion   uint8
    IP          [16]byte
    Connections uint32
    MsgPerSec   uint32
    BytesPerSec uint32
    CPUPercent  uint8
}

func (m *NodeMeta) Encode() []byte
func DecodeNodeMeta(data []byte) (*NodeMeta, error)
func (m *NodeMeta) Address() string  // "host:port"
func (m *NodeMeta) Load() NodeLoad
```

### LoadTracker

```go
// LoadTracker отслеживает нагрузку и обновляет NodeMeta.
type LoadTracker struct {
    mu              sync.Mutex
    current         NodeLoad
    lastPushed      NodeLoad
    delegate        MetaUpdater
    lastPushTime    time.Time     // время последнего push
    minPushInterval time.Duration // default: 5s
}

// shouldPush проверяет изменилась ли нагрузка >10% и прошёл ли cooldown.
func (t *LoadTracker) shouldPush() bool {
    // Cooldown check — предотвращает gossip storm
    if time.Since(t.lastPushTime) < t.minPushInterval {
        return false
    }

    // Connections: абсолютное изменение >10 или >10%
    connDiff := abs(t.current.Connections - t.lastPushed.Connections)
    if connDiff > 10 || float64(connDiff)/float64(t.lastPushed.Connections) > 0.1 {
        return true
    }

    // CPU: изменение >10%
    cpuDiff := abs(t.current.CPUUsage - t.lastPushed.CPUUsage)
    if cpuDiff > 10 {
        return true
    }

    return false
}
```

### Интеграция с GossipDelegate

```go
// NodeMeta возвращает метаданные ноды.
func (d *GossipDelegate) NodeMeta(limit int) []byte {
    meta := &NodeMeta{
        Version:     NodeMetaVersion,
        Pubkey:      d.publicKey,
        Port:        d.config.QUICPort,
        IPVersion:   4,
        Connections: d.loadTracker.Current().Connections,
        // ...
    }
    return meta.Encode()
}
```

### Интеграция с GossipEventDelegate

```go
// NotifyJoin вызывается когда нода присоединяется.
func (d *GossipEventDelegate) NotifyJoin(node *memberlist.Node) {
    meta, err := DecodeNodeMeta(node.Meta)
    if err != nil {
        return
    }

    // Сохраняем публичный ключ для верификации ConnEvent
    d.keyStore.SetNodePublicKey(node.Name, meta.Pubkey[:])

    // Сохраняем адрес для NodeSender
    d.addressStore.SetNodeAddress(node.Name, meta.Address())
}

// NotifyUpdate вызывается при обновлении метаданных.
func (d *GossipEventDelegate) NotifyUpdate(node *memberlist.Node) {
    // Аналогично NotifyJoin
}
```

### Обоснование формата

| Критерий | Protobuf | Compact Binary | Выбор |
|----------|----------|----------------|-------|
| Размер | ~80-100 bytes | 65 bytes | Binary |
| MTU fit | Возможны проблемы | Гарантированно | Binary |
| Частота | Каждый alive | Каждый alive | Binary (меньше overhead) |
| Расширяемость | Отличная | Через version | Binary (формат фиксирован) |
| Парсинг | Reflection | Manual | Binary (быстрее) |

---

## Альтернативы

### 1. Protobuf для NodeMeta

**Отвергнуто** потому что:
- NodeMeta передаётся с каждым alive message (частые операции)
- memberlist имеет ограничение на размер meta (~1KB, зависит от MTU)
- Формат фиксирован, расширяемость protobuf не нужна
- Binary парсинг быстрее и проще

### 2. Eager connect для NodeSender

**Отвергнуто** потому что:
- При старте кластера из N нод создаётся N*(N-1) соединений одновременно
- Thundering herd при рестарте кластера
- Lazy connect создаёт соединение только при необходимости

### 3. Доставка на одно устройство (round-robin)

**Отвергнуто** потому что:
- Клиент ожидает получить сообщение на всех устройствах
- Дедупликация по nonce уже реализована на клиенте
- Простота реализации (не нужен round-robin state)

---

## Последствия

### Положительные

- Завершает интеграцию Directed Routing
- Все компоненты следуют существующим паттернам (DI, interfaces)
- NodeMeta компактный и эффективный
- Lazy connect минимизирует начальную нагрузку
- Thread-safe во всех компонентах

### Отрицательные

- Добавляется ~500-700 строк кода
- Новая зависимость между GossipDelegate и LoadTracker
- Binary формат NodeMeta требует версионирования

### Риски

| Риск | Вероятность | Митигация |
|------|-------------|-----------|
| NodeMeta не влезает в MTU | Низкая | 65 bytes << MTU ~1400 |
| Load thrashing | Средняя | Threshold 10% + hysteresis |
| Reconnect storm при partition | Средняя | Backoff cap 5s + unhealthy state + jitter ±20% |
| Load gossip storm | Средняя | Threshold 10% + cooldown 5s |

---

## Security Considerations

1. **mTLS для NodeSender** — согласно ADR-0003 Решение 7
2. **Memberlist encryption** — AES-256-GCM через SecretKey
3. **NodeMeta.Pubkey** — используется для верификации ConnEvent подписей
4. **NodeAddressStore** — заполняется только из verified NodeMeta

**Требуется Security Review** перед реализацией.

---

## Ссылки

- ADR-0003: Улучшения архитектуры Quill Core
- `internal/core/router.go` — интерфейсы NodeSender, LocalDeliverer
- `internal/core/gossip_delegate.go` — GossipDelegate
- `internal/core/gossip_events.go` — GossipEventDelegate
- `internal/core/node_key_provider.go` — NodeKeyStore
