# ADR-0005: Миграция internal/ в pkg/ и архитектура WebRTC P2P

## Статус
**Partially Implemented** (структура pkg/core/ реализована)

## Контекст

### Исходное состояние
- **internal/core/** (~70 Go файлов) — серверная логика кластера
- **internal/client/** (8 Go файлов) — клиентская логика подключения
- **pkg/proto/** — сгенерированный protobuf код
- **pkg/challenge/** — утилиты для challenge генерации

### Проблемы
1. **Приватность internal/** — TUI и Desktop могут использовать напрямую, но внешний SDK потребует дублирования
2. **Отсутствие P2P слоя** — WebRTC типы в proto есть, реализации нет
3. **Контроль доступа** — нет blacklist/whitelist/DND

---

## Решение 1: Структура pkg/

### Модульная структура с подпакетами (реализовано)

```
client/                       # Клиентская логика (в корне проекта)
├── access.go                 # Access Control (типы + Controller + Store interface)
└── ...                       # Другая клиентская логика

pkg/
├── proto/                    # [существует] Сгенерированный protobuf
├── challenge/                # [существует] Challenge генерация
│
├── core/                     # Серверная логика
│   ├── proto/v1/             # Protobuf для core
│   ├── store/                # Хранилища (pubkey, connmap, node_address, node_load, node_key)
│   ├── auth/                 # Аутентификация (authenticator, challenge, used_challenges)
│   ├── transport/            # Транспорт (quic, websocket, quic_config)
│   ├── conn/                 # Соединения (client_connection, store, guards) + errors
│   ├── routing/              # Маршрутизация (router, local_deliverer, node_sender, node_selector) + errors
│   ├── ratelimit/            # Rate limiting (token_bucket, conn_event_limiter, ip_tracker) + errors
│   ├── tlsconf/              # TLS конфигурация (config, provider, verifier)
│   ├── metrics/              # Метрики (cpu_provider, load_tracker, stats, interfaces)
│   ├── cluster/              # ← ВЕРХНИЙ ПАКЕТ: кластеризация + координация
│   │   ├── config.go         # Конфигурация кластера
│   │   ├── memberlist.go     # Memberlist интеграция
│   │   ├── gossip_*.go       # Gossip протокол
│   │   ├── node_meta.go      # Метаданные ноды
│   │   ├── conn_event.go     # События соединений
│   │   ├── meta_updater.go   # Обновление метаданных
│   │   ├── websocket_server.go  # WebSocket сервер (точка входа)
│   │   └── errors.go         # Ошибки кластера
│   └── client/               # Клиентская логика подключения к ядру
│       ├── connection.go
│       ├── transport.go
│       └── auth.go
│
└── p2p/                      # WebRTC P2P
    ├── signaling/            # [реализовано] Signaling через ядро
    ├── peer.go
    ├── manager.go
    └── events.go
    # P2P потребляет интерфейс AccessChecker для принятия решений
```

### Распределение ошибок по пакетам

| Пакет | Ошибки |
|-------|--------|
| `conn/errors.go` | `Err0RTTDataRejected`, `ErrHandshakeNotComplete`, `ErrConnectionClosed`, `ErrNoTLSConnection`, `ErrUnexpectedMessageType` |
| `routing/errors.go` | `ErrRecipientNotFound`, `ErrTargetNodeUnavailable`, `ErrSenderClosed`, `ErrUnknownNode` |
| `ratelimit/errors.go` | `ErrRateLimitExceeded` |
| `cluster/errors.go` | `ErrClusterAlreadyStarted`, `ErrClusterNotStarted`, `ErrClusterShutdown`, `ErrNoSeedNodes`, `ErrJoinFailed`, `ErrUnknownNode`, `ErrRateLimitExceeded`, encryption key errors, node meta errors |
| `transport/transport.go` | `ErrConnectionClosed`, `ErrMessageTooLarge` |

### Граф зависимостей

```
proto/v1
    ↑
store/
    ↑
auth/
    ↑
transport/ (+ quic_config)
    ↑
conn/
    ↑
routing/
    ↑
ratelimit/
    ↑
tlsconf/
    ↑
metrics/
    ↑
cluster/ ← верхний пакет, точка координации (websocket_server)
```

### Обоснование
- 70+ файлов — flat структура неуправляема
- Возможность частичного импорта
- Чёткое разделение ответственности
- **cluster/** как верхний пакет — логично объединяет серверную инфраструктуру ноды
- Нет отдельного `server/` — websocket_server часть cluster/

---

## Решение 2: WebRTC интеграция

### Signaling через ядро

```go
type SignalingTransport interface {
    SendOffer(ctx context.Context, toPubkey Pubkey, offer SignedOffer) error
    SendAnswer(ctx context.Context, toPubkey Pubkey, answer SignedAnswer) error
    SendCandidate(ctx context.Context, toPubkey Pubkey, candidate webrtc.ICECandidateInit) error
    OnOffer(func(fromPubkey Pubkey, offer SignedOffer))
    OnAnswer(func(fromPubkey Pubkey, answer SignedAnswer))
    OnCandidate(func(fromPubkey Pubkey, candidate webrtc.ICECandidateInit))
}
```

### Защита от MITM: подпись SDP

**Проблема:** DTLS fingerprint в SDP не привязан к ed25519 pubkey клиента. Атакующий может перехватить SDP и подменить fingerprint на свой.

**Решение:** Клиент подписывает DTLS fingerprint своим ed25519 ключом:

```go
// SignedOffer содержит SDP с криптографической привязкой к ed25519 identity
type SignedOffer struct {
    SDP             string  // Полный SDP
    DTLSFingerprint []byte  // Извлечённый fingerprint из SDP (SHA-256)
    Signature       []byte  // ed25519.Sign(privateKey, DTLSFingerprint)
}

type SignedAnswer struct {
    SDP             string
    DTLSFingerprint []byte
    Signature       []byte
}
```

**Верификация на стороне получателя:**
1. Извлечь fingerprint из SDP
2. Сравнить с `DTLSFingerprint` в сообщении
3. Верифицировать `Signature` через `ed25519.Verify(fromPubkey, DTLSFingerprint, Signature)`
4. При ICE connected — сравнить DTLS fingerprint соединения с подписанным

**Почему это работает:**
- Атакующий не может подменить fingerprint — у него нет приватного ключа отправителя
- Ядро заполняет `from_pubkey` authenticated — подмена невозможна
- При соединении проверяется соответствие fingerprint

### Лимиты signaling

```go
const (
    MaxSDPSize           = 64 * 1024   // 64KB — достаточно для сложных SDP
    MaxCandidatesPerPeer = 50          // Лимит ICE candidates на соединение
    CandidateRateLimit   = 10          // Максимум candidates/sec от одного peer
    SignalingTimeout     = 30 * time.Second
)
```

**Обоснование лимитов:**
- 50 candidates покрывает сложные NAT сценарии (STUN/TURN + relay)
- 10/sec предотвращает flooding без влияния на UX
- 64KB SDP — запас для будущих расширений

### PeerConnection wrapper

```go
type PeerConnection struct {
    remotePubkey Pubkey
    pc           *webrtc.PeerConnection
    signaling    SignalingTransport
    access       access.Controller
    state        ConnectionState
}

type ConnectionState int
const (
    StateDisconnected ConnectionState = iota
    StateConnecting
    StateConnected
    StateFailed
    StateRelayFallback  // Fallback через ядро
)
```

### Fallback на relay
Если P2P не удаётся (ICE failed, timeout 30s):
- Переключиться на `StateRelayFallback`
- Использовать ядро как relay (существующий Envelope flow)
- Уведомить UI через `EventConnectionTypeChanged`

---

## Решение 3: Контроль доступа

### Архитектура

```
┌─────────────────────────────────────────────────────────────┐
│                     TUI / Desktop                            │
│                                                              │
│  ┌─────────────────┐    ┌──────────────────────────────┐   │
│  │ SQLite Store    │───►│ client.AccessController      │   │
│  │ (реализует      │    │ (бизнес-логика)              │   │
│  │  AccessStore)   │    └──────────────────────────────┘   │
│  └─────────────────┘                 │                      │
│                                      │ реализует            │
│                                      ▼                      │
│              ┌───────────────────────────────┐              │
│              │ pkg/p2p.AccessChecker         │ (интерфейс)  │
│              │ CanConnect(ctx, pubkey) bool  │              │
│              └───────────────┬───────────────┘              │
│                              │ потребляет                   │
│                              ▼                              │
│              ┌───────────────────────────────┐              │
│              │ pkg/p2p.PeerManager           │              │
│              └───────────────────────────────┘              │
└─────────────────────────────────────────────────────────────┘
```

**Принцип:**
- P2P слой потребляет интерфейс `AccessChecker` — не знает о blacklist/whitelist/DND
- `client.AccessController` потребляет интерфейс `AccessStore` — не знает о SQLite
- SQLite реализация `AccessStore` инжектируется извне

### pkg/p2p — потребляет интерфейс AccessChecker

```go
// pkg/p2p/access.go

type AccessChecker interface {
    CanConnect(ctx context.Context, pubkey Pubkey) bool
}

type PeerManager struct {
    access AccessChecker
}

func (m *PeerManager) handleIncomingRequest(ctx context.Context, from Pubkey) {
    if !m.access.CanConnect(ctx, from) {
        return // молча игнорируем
    }
    // продолжаем установку соединения
}
```

### client/access.go — Controller + типы + AccessStore interface

```go
// client/access.go — один файл со всем

// Типы
type Pubkey [32]byte
type AccessMode int    // Open, WhitelistOnly, DoNotDisturb
type AccessDecision int // Allow, Deny, DenyDND

// Интерфейс storage (реализуется SQLite store)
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

// Controller — бизнес-логика
type AccessController struct {
    store AccessStore
    mode  AccessMode
}

func NewAccessController(store AccessStore) (*AccessController, error)

// Реализует pkg/p2p.AccessChecker
func (c *AccessController) CanConnect(ctx context.Context, pubkey Pubkey) bool

// API для UI
func (c *AccessController) Check(ctx context.Context, pubkey Pubkey) AccessDecision
func (c *AccessController) SetMode(ctx context.Context, mode AccessMode) error
func (c *AccessController) AddToBlacklist(ctx context.Context, pubkey Pubkey) error
func (c *AccessController) RemoveFromBlacklist(ctx context.Context, pubkey Pubkey) error
func (c *AccessController) AddToWhitelist(ctx context.Context, pubkey Pubkey) error
func (c *AccessController) RemoveFromWhitelist(ctx context.Context, pubkey Pubkey) error
func (c *AccessController) ListBlacklist(ctx context.Context) ([]Pubkey, error)
func (c *AccessController) ListWhitelist(ctx context.Context) ([]Pubkey, error)
```

### SQLite реализация AccessStore (отдельно)

SQLite store реализует `AccessStore` и инжектируется в `AccessController`:

```go
// Где-то в приложении (main или отдельный пакет)

type SQLiteAccessStore struct {
    db *sql.DB
}

func NewSQLiteAccessStore(db *sql.DB) (*SQLiteAccessStore, error)
// реализует все методы AccessStore
```

```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;

CREATE TABLE IF NOT EXISTS access_mode (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    mode INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS blacklist (
    pubkey BLOB PRIMARY KEY,
    added_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS whitelist (
    pubkey BLOB PRIMARY KEY,
    added_at INTEGER NOT NULL
);
```

### Использование

```go
// cmd/quill-tui/main.go

db, _ := sql.Open("sqlite", "~/.quill/data.db")
accessStore, _ := storage.NewSQLiteAccessStore(db)
accessCtrl, _ := client.NewAccessController(accessStore)

// P2P получает только интерфейс
peerManager := p2p.NewPeerManager(signaling, accessCtrl)

// UI использует полный API
accessCtrl.AddToBlacklist(ctx, spammerPubkey)
accessCtrl.SetMode(ctx, client.AccessModeDoNotDisturb)
```

### Поведение
- Заблокированные — молча игнорируются (P2P не устанавливает соединение)
- При добавлении в blacklist — Controller уведомляет PeerManager через callback для разрыва соединения
- Режимы переключаются в runtime

### Разрыв соединений при блокировке

```go
// client/access/controller.go

type Controller struct {
    // Callback для уведомления о блокировке
    onBlocked func(pubkey Pubkey)
}

// SetOnBlocked регистрирует callback для разрыва соединений
func (c *Controller) SetOnBlocked(fn func(pubkey Pubkey)) {
    c.onBlocked = fn
}

func (c *Controller) AddToBlacklist(ctx context.Context, pubkey Pubkey) error {
    if err := c.store.AddBlacklist(ctx, pubkey); err != nil {
        return err
    }

    // Уведомляем PeerManager для разрыва соединения
    if c.onBlocked != nil {
        c.onBlocked(pubkey)
    }
    return nil
}
```

```go
// Использование в main
accessCtrl.SetOnBlocked(func(pubkey access.Pubkey) {
    peerManager.Disconnect(pubkey)
})
```

---

## Решение 4: События для UI

```go
type Event interface { eventMarker() }

type EventIncomingRequest struct { RemotePubkey Pubkey }
type EventICEProgress struct { RemotePubkey Pubkey; State string }
type EventConnected struct { RemotePubkey Pubkey; Direct bool }
type EventDisconnected struct { RemotePubkey Pubkey; Reason string }
type EventConnectionTypeChanged struct { RemotePubkey Pubkey; Direct bool }
type EventError struct { RemotePubkey Pubkey; Error error }
type EventAccessDenied struct { RemotePubkey Pubkey; Decision Decision }
```

---

## Альтернативы

### Структура pkg/core/

| Вариант | Описание | Решение |
|---------|----------|---------|
| Flat | Все файлы в одном пакете | Отклонено: 70+ файлов |
| Domain-driven | cluster/server/client | Отклонено: размывает границы |
| Facades | internal + pkg обёртки | Отклонено: дублирование |
| **Модульная** | Подпакеты по ответственности | **Выбрано** |
| Отдельный server/ | WebSocket/QUIC серверы в server/ | Отклонено: cluster/ уже точка координации |
| Отдельный node/ | Серверная инфраструктура в node/ | Отклонено: cluster/ логичнее как верхний пакет |

### Хранение access control

| Вариант | Описание | Решение |
|---------|----------|---------|
| In-memory | Потеря при перезапуске | Отклонено |
| JSON/YAML | Файловое хранение | Отклонено: сложные атомарные обновления |
| **SQLite** | Встроенная БД | **Выбрано**: атомарность, query |

### Расположение Access Control

| Вариант | Описание | Решение |
|---------|----------|---------|
| pkg/p2p/access | Логика внутри P2P пакета | Отклонено: P2P не должен знать о blacklist/whitelist |
| pkg/core/client | В серверном клиентском пакете | Отклонено: смешивает серверную и клиентскую логику |
| client/access/ | Отдельный пакет с несколькими файлами | Отклонено: избыточная структура |
| **client/access.go** | Один файл в корне проекта | **Выбрано**: простота |

**Обоснование:**
- P2P (`pkg/p2p`) — потребляет интерфейс `AccessChecker`
- Controller (`client/access.go`) — потребляет интерфейс `AccessStore`
- SQLite store — реализует `AccessStore`, инжектируется извне
- Двойная абстракция: P2P не знает о режимах, Controller не знает о SQLite
- Тестируемость: легко подменить оба интерфейса на mock

---

## Последствия

### Положительные
- Публичный API для внешних клиентов
- Модульность — частичный импорт
- P2P ready для TUI/Desktop
- Персистентный контроль доступа
- **internal/core/ удалён** — весь код в pkg/core/
- Ошибки распределены по пакетам — не нужен центральный errors.go

### Отрицательные
- 10+ пакетов вместо 2
- Миграция всех тестов (частично завершена)
- Длинные импорты

### Текущий статус реализации
- ✅ Структура pkg/core/ создана (11 подпакетов)
- ✅ internal/core/ удалён
- ✅ Ошибки распределены по пакетам
- ✅ cluster/ как верхний пакет с websocket_server
- ⏳ Интеграционные тесты требуют переработки
- ⏳ pkg/p2p/ — не начато

### Риски

| Риск | Вероятность | Митигация |
|------|-------------|-----------|
| Циклические зависимости | Средняя | Интерфейсы, DI |
| pion/webrtc баги | Низкая | Интеграционные тесты |
| SQLite concurrency | Низкая | WAL mode, busy_timeout |
| MITM при handshake | Низкая | Подпись DTLS fingerprint ed25519 ключом |
| ICE flooding | Низкая | Rate limiting 10/sec, max 50 candidates |
| Blacklist race | Низкая | Атомарный CheckAndProcess |

---

## Security Considerations

### STRIDE анализ

| Threat | Митигация |
|--------|-----------|
| **Spoofing** (MITM WebRTC) | Подпись DTLS fingerprint ed25519 ключом |
| **Tampering** (SDP modification) | Верификация подписи перед использованием |
| **Repudiation** | ed25519 подпись неотказуема |
| **Information Disclosure** | DTLS шифрование после handshake |
| **DoS** (ICE flooding) | Rate limiting + max candidates |
| **Elevation** (blacklist bypass) | Атомарный CheckAndProcess |

### Верификация WebRTC fingerprint

```
┌─────────┐                    ┌─────────┐
│ Alice   │                    │  Bob    │
└────┬────┘                    └────┬────┘
     │                              │
     │  1. Create Offer             │
     │  2. Extract DTLS fingerprint │
     │  3. Sign(privKey, fingerprint)│
     │                              │
     │ ─────── SignedOffer ──────► │
     │                              │
     │                4. Verify(alicePubkey, sig)
     │                5. Compare fingerprint with SDP
     │                              │
     │                6. Create Answer
     │                7. Sign(privKey, fingerprint)
     │                              │
     │ ◄────── SignedAnswer ─────  │
     │                              │
     │ 8. Verify(bobPubkey, sig)   │
     │ 9. ICE + DTLS handshake     │
     │                              │
     │ 10. On connected: verify     │
     │     remote fingerprint       │
     │     matches signed value     │
     │                              │
```

### Дополнительные рекомендации
1. Rate limiting signaling на уровне ядра (отдельная задача)
2. Мониторинг аномалий ICE (слишком много candidates)
3. Logging security events для аудита

---

## Ссылки
- ADR-0002: Архитектура Quill Core
- ADR-0003: Core Improvements
- ADR-0004: Directed Routing Components
- https://github.com/pion/webrtc
- https://datatracker.ietf.org/doc/html/rfc8827 (WebRTC Security)
