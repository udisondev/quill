# ADR-0003: Улучшения архитектуры Quill Core

## Статус
Proposed

## Контекст
Ревью ADR-0002 выявило проблемы с производительностью и отказоустойчивостью:
- Flooding routing не масштабируется (O(N) сообщений)
- Challenge-response уязвим к replay атакам
- Rate limiting не специфицирован
- Load balancing только по connections
- Параметры QUIC не определены
- Нет fallback при блокировке UDP

Этот ADR дополняет и частично заменяет решения из ADR-0002.

---

## Решение 1: Directed Routing

**Заменяет:** ADR-0002 Решение 1 (Flooding)

### Подход
Каждая нода знает расположение всех pubkey через gossip. Сообщение идёт напрямую к нужной ноде.

### Алгоритм
```
Client A отправляет сообщение для pubkey_B:

1. A → Node1 (одна из 3 нод клиента)
2. Node1 проверяет connMap: pubkey_B → [Node5]
3. Node1 → Node5 (напрямую)
4. Node5 доставляет клиенту B
```

### Gossip ConnMap
```go
// Каждая нода хранит и синхронизирует через memberlist
type ConnMap struct {
    mu    sync.RWMutex
    conns map[[32]byte][]NodeID  // pubkey → nodes где подключён
}

// События для gossip broadcast (с защитой от poisoning)
type ConnEvent struct {
    Type      ConnEventType  // Connect | Disconnect
    Pubkey    [32]byte
    NodeID    NodeID
    Timestamp int64          // unix timestamp события
    Signature [64]byte       // ed25519 подпись ноды-источника
}

// Верификация перед принятием события
func (e *ConnEvent) Verify(nodePublicKey ed25519.PublicKey) bool {
    // Формируем данные для подписи
    data := make([]byte, 1+32+len(e.NodeID)+8)
    data[0] = byte(e.Type)
    copy(data[1:33], e.Pubkey[:])
    copy(data[33:33+len(e.NodeID)], e.NodeID)
    binary.BigEndian.PutUint64(data[33+len(e.NodeID):], uint64(e.Timestamp))

    return ed25519.Verify(nodePublicKey, data, e.Signature[:])
}
```

### Gossip Security
- Каждый ConnEvent подписан ed25519 ключом ноды-источника
- Принимающая нода верифицирует подпись перед обновлением connMap
- Rate limit: max 100 ConnEvent/sec от одной ноды
- Timestamp окно: ±30 сек (защита от replay старых событий)

```go
type ConnEventLimiter struct {
    mu      sync.RWMutex
    buckets map[NodeID]*TokenBucket
}

func (l *ConnEventLimiter) Allow(nodeID NodeID) bool {
    l.mu.Lock()
    defer l.mu.Unlock()

    bucket, ok := l.buckets[nodeID]
    if !ok {
        bucket = NewTokenBucket(100, 200)  // 100/sec, burst 200
        l.buckets[nodeID] = bucket
    }
    return bucket.Allow()
}
```

### Сценарии
| Ситуация | Действие |
|----------|----------|
| pubkey найден в connMap | Отправить на ноду напрямую |
| pubkey не найден | Вернуть ошибку клиенту |
| Целевая нода недоступна | Вернуть ошибку клиенту, клиент ретраит через другую ноду |
| Клиент подключён к N нодам | Записи для всех N нод в connMap |

### Обоснование
- O(1) вместо O(N) — горизонтальное масштабирование
- Gossip overhead минимален: ~64 bytes на connect/disconnect
- При 1000 connect/sec: ~64 KB/sec gossip трафика

---

## Решение 2: Усиленный Challenge-Response

**Дополняет:** ADR-0002 Решение 2

### Проблемы оригинала
1. Replay attack: перехваченная подпись может быть использована повторно
2. Нет привязки к TLS сессии: MITM может переиспользовать подпись

### Улучшенный протокол
```
1. Клиент подключается через QUIC (TLS 1.3)
2. Нода формирует challenge:
   challenge = random(32) || tls_session_id || timestamp || challenge_id(8)
3. Нода сохраняет challenge_id в used_challenges (TTL = 10 сек)
4. Нода отправляет challenge клиенту
5. Клиент подписывает: signature = Sign(ed25519_private, challenge)
6. Клиент отправляет: pubkey || signature
7. Нода верифицирует:
   - challenge_id не использован (нет в used_challenges)
   - Подпись валидна для pubkey
   - tls_session_id совпадает с текущей сессией
   - timestamp в пределах допустимого окна (±5 сек)
8. Нода помечает challenge_id как использованный
```

### Структура Challenge
```go
type Challenge struct {
    Random       [32]byte  // crypto/rand
    TLSSessionID [32]byte  // из QUIC connection
    Timestamp    int64     // unix timestamp
    ChallengeID  [8]byte   // одноразовый идентификатор
}

func (c Challenge) Bytes() []byte {
    buf := make([]byte, 80)
    copy(buf[0:32], c.Random[:])
    copy(buf[32:64], c.TLSSessionID[:])
    binary.BigEndian.PutUint64(buf[64:72], uint64(c.Timestamp))
    copy(buf[72:80], c.ChallengeID[:])
    return buf
}

// Хранилище использованных challenge_id (на ноде)
type UsedChallenges struct {
    mu   sync.RWMutex
    used map[[8]byte]time.Time  // challenge_id → expiry time
}

func (u *UsedChallenges) IsUsed(id [8]byte) bool {
    u.mu.RLock()
    defer u.mu.RUnlock()
    _, exists := u.used[id]
    return exists
}

func (u *UsedChallenges) MarkUsed(id [8]byte) {
    u.mu.Lock()
    defer u.mu.Unlock()
    u.used[id] = time.Now().Add(10 * time.Second)
}

// Периодическая очистка expired entries
func (u *UsedChallenges) Cleanup() {
    u.mu.Lock()
    defer u.mu.Unlock()
    now := time.Now()
    for id, expiry := range u.used {
        if now.After(expiry) {
            delete(u.used, id)
        }
    }
}
```

### Гарантии
- Replay невозможен: TLS session ID уникален для каждого соединения
- Timestamp ±5 сек предотвращает использование старых challenge
- ChallengeID одноразовый — нода отвергает повторное использование
- Random предотвращает precomputation
- TTL 10 сек для used_challenges достаточен при окне ±5 сек

---

## Решение 3: Rate Limiting

**Дополняет:** ADR-0002 Решение 5

### Стратегия
Token Bucket на нескольких уровнях с graceful degradation.

### Уровни
```go
type RateLimitConfig struct {
    // Per pubkey (после аутентификации)
    PerPubkey struct {
        Rate     int           // 100 msg/sec
        Burst    int           // 200 msg burst
        OnExceed ExceedAction  // DropWithWarning
    }

    // Per IP (до аутентификации)
    PerIP struct {
        Rate     int           // 50 msg/sec
        Burst    int           // 100 msg burst
        OnExceed ExceedAction  // DropSilent
    }

    // Per IP Aggregate — сумма всех pubkeys с одного IP (защита от Sybil)
    // Атакующий может создать множество keypairs бесплатно,
    // но все они будут с одного IP
    PerIPAggregate struct {
        Rate     int           // 200 msg/sec (сумма всех pubkeys с IP)
        Burst    int           // 400 msg burst
        OnExceed ExceedAction  // DropSilent
    }

    // Per connection
    PerConnection struct {
        Rate     int           // 100 msg/sec
        Burst    int           // 150 msg burst
        OnExceed ExceedAction  // Backpressure
    }

    // Global (защита ноды)
    Global struct {
        Rate     int           // 10000 msg/sec
        Burst    int           // 15000 msg burst
        OnExceed ExceedAction  // RejectNewConnections
    }
}

type ExceedAction int
const (
    DropSilent      ExceedAction = iota  // Drop без feedback (защита от DoS)
    DropWithWarning                       // Drop + warning клиенту
    Backpressure                          // QUIC flow control
    Disconnect                            // Разрыв соединения
    RejectNewConnections                  // Не принимать новые подключения
)
```

### Порядок проверки
```
Входящее сообщение:
1. Global limit → RejectNewConnections если превышен
2. PerIP limit → DropSilent если превышен (до auth)
3. [Auth happens]
4. PerIPAggregate limit → DropSilent если превышен (Sybil protection)
5. PerPubkey limit → DropWithWarning если превышен
6. PerConnection limit → Backpressure если превышен
7. Route message
```

### Sybil Attack Mitigation
Проблема: ed25519 keypairs генерируются бесплатно. Атакующий может создать 1000 keypairs
и получить 1000 × 100 = 100,000 msg/sec с одного IP.

Решение: PerIPAggregate лимитирует суммарный трафик со всех pubkeys одного IP.
При 200 msg/sec на IP, атакующий получает только 200 msg/sec независимо от количества keypairs.

```go
type IPAggregateTracker struct {
    mu      sync.RWMutex
    buckets map[netip.Addr]*TokenBucket  // IP → aggregate bucket
}

func (t *IPAggregateTracker) Allow(ip netip.Addr) bool {
    t.mu.Lock()
    defer t.mu.Unlock()

    bucket, ok := t.buckets[ip]
    if !ok {
        bucket = NewTokenBucket(200, 400)  // rate, burst
        t.buckets[ip] = bucket
    }
    return bucket.Allow()
}
```

### Обоснование Token Bucket
- Лучше для bursty traffic (messaging паттерн)
- Память: ~16 bytes на bucket vs ~1KB для sliding window
- Для 10K pubkeys: ~160KB vs ~10MB

---

## Решение 4: Композитный Load Balancing

**Заменяет:** ADR-0002 Решение 6

### Проблема оригинала
Только количество connections не отражает реальную нагрузку.

### Композитная метрика
```go
type NodeLoad struct {
    Connections   int     // Количество подключений
    MessagesPerSec float64 // Сообщений в секунду
    BytesPerSec   float64 // Байт в секунду
    CPUUsage      float64 // 0.0 - 1.0
}

func (n NodeLoad) Score() float64 {
    // Веса подобраны эмпирически
    const (
        wConn = 0.3
        wMsg  = 0.3
        wBytes = 0.2
        wCPU  = 0.2
    )

    // Нормализация к 0-1
    connNorm := float64(n.Connections) / 10000.0
    msgNorm := n.MessagesPerSec / 1000.0
    bytesNorm := n.BytesPerSec / (10 * 1024 * 1024) // 10 MB/sec

    return wConn*connNorm + wMsg*msgNorm + wBytes*bytesNorm + wCPU*n.CPUUsage
}
```

### Алгоритм выбора нод для клиента
```
Клиент запрашивает список нод:

1. Нода собирает load scores всех нод из gossip
2. Сортирует по score (ascending)
3. Выбирает 3 ноды с минимальным score
4. Если текущая нода в топ-3 — включает себя
5. Возвращает клиенту список с load scores
6. Клиент сам выбирает к каким подключаться
```

### Sticky Sessions
```go
type Connection struct {
    Pubkey      [32]byte
    LastMessage time.Time
    // ...
}

func (c *Connection) IsActive() bool {
    return time.Since(c.LastMessage) < 30*time.Second
}

// Redirect только для неактивных соединений
func (n *Node) ShouldRedirect(conn *Connection) bool {
    if conn.IsActive() {
        return false  // Не прерывать активную сессию
    }
    return n.load.Score() > n.cluster.MinScore() + 0.2  // Гистерезис
}
```

### Обоснование
- Клиент выбирает сам — нет redirect overhead
- Sticky sessions — не ломает WebRTC signaling
- Гистерезис 0.2 — предотвращает осцилляции

---

## Решение 5: Параметры QUIC

**Дополняет:** ADR-0001

### Рекомендуемая конфигурация
```go
quicConfig := &quic.Config{
    // Streams
    MaxIncomingStreams:     256,
    MaxIncomingUniStreams:  256,

    // Flow control
    InitialStreamReceiveWindow:     1 << 20,   // 1 MB
    MaxStreamReceiveWindow:         6 << 20,   // 6 MB
    InitialConnectionReceiveWindow: 2 << 20,   // 2 MB
    MaxConnectionReceiveWindow:     15 << 20,  // 15 MB

    // Timeouts
    MaxIdleTimeout:        5 * time.Minute,
    HandshakeIdleTimeout:  10 * time.Second,
    KeepAlivePeriod:       30 * time.Second,

    // 0-RTT для быстрого reconnect
    Allow0RTT:             true,
}
```

### Обоснование
| Параметр | Значение | Причина |
|----------|----------|---------|
| MaxIncomingStreams | 256 | Burst из 256 параллельных сообщений |
| KeepAlivePeriod | 30s | NAT timeout обычно 60-120s |
| HandshakeIdleTimeout | 10s | Быстрый fail на плохих сетях |
| Allow0RTT | true | Критично для mobile reconnect |
| MaxStreamReceiveWindow | 6 MB | Достаточно для файлов |

### 0-RTT Security Constraints

**Риск:** RFC 9001 предупреждает о replay атаках при использовании 0-RTT.
Атакующий может записать и переиграть 0-RTT данные.

**Ограничения:**
1. 0-RTT используется ТОЛЬКО для session resumption handshake
2. Challenge-response аутентификация ВСЕГДА происходит в 1-RTT фазе
3. Бизнес-сообщения отправляются только после полного handshake
4. Все данные в 0-RTT должны быть идемпотентными

```
Безопасный flow:
1. [0-RTT] Клиент отправляет ClientHello (resumption)
2. [1-RTT] Нода отправляет challenge
3. [1-RTT] Клиент отправляет подпись
4. [1-RTT] Нода верифицирует → клиент аутентифицирован
5. [1-RTT] Бизнес-сообщения

Небезопасный flow (ЗАПРЕЩЁН):
1. [0-RTT] Клиент отправляет сообщение ← replay возможен!
```

**Реализация:**
```go
func (n *Node) HandleConnection(conn quic.Connection) {
    // Проверяем, что это не 0-RTT данные
    if conn.ConnectionState().TLS.HandshakeComplete {
        // Full handshake, безопасно продолжать
    }

    // Для 0-RTT: только принимаем ClientHello, не обрабатываем данные
    // до завершения handshake
}
```

---

## Решение 6: WebSocket Fallback

**Дополняет:** ADR-0001

### Проблема
~5% корпоративных сетей блокируют UDP.

### Стратегия
```
Клиент при подключении:
1. Попробовать QUIC (UDP:443)
2. Timeout 3 секунды или явный reject
3. Fallback на WebSocket (TCP:443)
4. Работать через WebSocket с деградацией
```

### Деградация при WebSocket
| Аспект | QUIC | WebSocket | Влияние |
|--------|------|-----------|---------|
| Latency | Baseline | +50-100ms | HOL blocking |
| Throughput | Baseline | -10-20% | TCP congestion |
| Reconnect | 0-RTT | Full handshake | +200ms |
| Migration | Да | Нет | Reconnect при смене сети |

### Реализация
```go
type Transport interface {
    Send(envelope *Envelope) error
    Receive() (*Envelope, error)
    Close() error
}

type QUICTransport struct { /* ... */ }
type WebSocketTransport struct { /* ... */ }

func Connect(addr string) (Transport, error) {
    // Try QUIC first
    ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
    defer cancel()

    if transport, err := ConnectQUIC(ctx, addr); err == nil {
        return transport, nil
    }

    // Fallback to WebSocket
    return ConnectWebSocket(addr)
}
```

### Security Notes

**WebSocket уязвимости:**
- TCP подвержен SYN flood (в отличие от QUIC с address validation)
- Нет встроенной защиты от connection exhaustion

**Митигации:**
1. Более строгие rate limits для WebSocket:
   - PerIP: 30 msg/sec (vs 50 для QUIC)
   - PerConnection: 50 msg/sec (vs 100 для QUIC)
2. SYN cookies на уровне OS/LB
3. Connection timeout: 30 sec (vs 5 min для QUIC)

```go
var webSocketRateLimits = RateLimitConfig{
    PerIP:         RateLimit{Rate: 30, Burst: 60},
    PerConnection: RateLimit{Rate: 50, Burst: 100},
}
```

### Обоснование
- Лучше деградация чем "не работает"
- Единый Transport interface — прозрачно для верхних слоёв
- 3 секунды timeout — достаточно для определения блокировки UDP

---

## Решение 7: Node-to-Node Authentication

**Статус:** Новое решение по результатам security review.

### Проблема
Memberlist gossip по умолчанию не шифрует и не аутентифицирует трафик между нодами.
Атакующий в сети может:
- Инжектировать fake gossip (ConnEvent poisoning)
- Перехватывать роутинговую информацию
- Выдавать себя за легитимную ноду

### Решение: Mutual TLS + Memberlist Encryption

```go
// 1. Каждая нода имеет TLS сертификат, подписанный cluster CA
type NodeConfig struct {
    // TLS для node-to-node
    TLSCert    tls.Certificate  // сертификат ноды
    TLSKey     crypto.PrivateKey
    ClusterCA  *x509.CertPool   // CA для верификации других нод

    // Memberlist encryption
    MemberlistKey [32]byte      // shared secret для gossip encryption
}

// 2. QUIC connections между нодами используют mutual TLS
func (n *Node) ConnectToNode(addr string) (quic.Connection, error) {
    tlsConfig := &tls.Config{
        Certificates: []tls.Certificate{n.config.TLSCert},
        RootCAs:      n.config.ClusterCA,
        ClientAuth:   tls.RequireAndVerifyClientCert,
        MinVersion:   tls.VersionTLS13,
    }
    return quic.DialAddr(n.ctx, addr, tlsConfig, n.quicConfig)
}

// 3. Memberlist с encryption
func (n *Node) MemberlistConfig() *memberlist.Config {
    cfg := memberlist.DefaultLANConfig()
    cfg.SecretKey = n.config.MemberlistKey[:]  // AES-256-GCM encryption
    return cfg
}
```

### Гарантии
- Взаимная аутентификация: обе стороны предъявляют сертификаты
- Шифрование: весь node-to-node трафик зашифрован (TLS 1.3)
- Gossip integrity: memberlist использует HMAC + AES-GCM

### Key Management
```
1. Cluster CA генерируется при создании кластера
2. Каждая нода получает сертификат от CA при регистрации
3. MemberlistKey распространяется out-of-band (например, через Vault)
4. Ротация ключей: сначала добавляется новый, потом удаляется старый
```

---

## Решение 8: Разделение ответственности

### Ядро отвечает за
- Аутентификация (challenge-response)
- Роутинг (directed routing)
- Rate limiting (защита от DoS)
- Identity guarantee (from_pubkey)
- Best-effort delivery

### Клиент отвечает за
- Подключение к 3 нодам (отказоустойчивость)
- Retry при отсутствии ACK от получателя
- Idempotency через nonce
- Хранение pending сообщений для retry
- E2E шифрование

---

## Последствия

### Положительные
- Directed routing: O(1) вместо O(N), масштабирование до 100+ нод
- Усиленный auth: защита от replay (challenge_id) и MITM (TLS binding)
- Rate limiting: защита от DoS на всех уровнях + Sybil protection
- Композитный load balancing: реальная нагрузка вместо просто connections
- WebSocket fallback: работа в корпоративных сетях
- Node-to-node auth: защита кластера от внутренних атак
- Gossip integrity: подписанные ConnEvent предотвращают poisoning

### Отрицательные
- Gossip connMap: дополнительный трафик (~64KB/sec при 1000 connect/sec)
- WebSocket fallback: деградация производительности для ~5% клиентов
- Сложность: больше кода для поддержки двух транспортов
- PKI overhead: требуется управление сертификатами для node-to-node

### Риски
- Gossip consistency: кратковременная inconsistency connMap при network partition
  - Митигация: клиент подключён к 3 нодам, ретраит через разные
- Token bucket memory: при 100K pubkeys ~1.6MB
  - Митигация: приемлемо, можно добавить LRU eviction
- Used challenges memory: при 1000 auth/sec × 10 sec TTL = 10K entries × 8 bytes = 80KB
  - Митигация: приемлемо, TTL-based cleanup
- Certificate expiry: протухшие сертификаты блокируют node-to-node
  - Митигация: мониторинг + автоматическая ротация

---

## Security Review Status

**Дата последнего ревью:** 2026-01-22
**Ревьюер:** security agent
**Статус:** APPROVED

Все критические проблемы из security review адресованы:
- [x] Timestamp window уменьшен до ±5 сек + одноразовый challenge_id
- [x] PerIPAggregate rate limit для Sybil mitigation
- [x] Подписи на ConnEvent для защиты от gossip poisoning
- [x] Документированы 0-RTT security constraints
- [x] Специфицирован node-to-node authentication

---

## Ссылки
- ADR-0001: QUIC как транспорт
- ADR-0002: Архитектура Quill Core (частично заменяется)
- https://github.com/quic-go/quic-go
- https://github.com/hashicorp/memberlist
- RFC 9001: Using TLS to Secure QUIC
- https://en.wikipedia.org/wiki/Sybil_attack
