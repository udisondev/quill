# Quill — Децентрализованный P2P мессенджер

## О проекте

**Quill** — децентрализованный P2P мессенджер с E2E шифрованием. Название отражает:
- Созвучие с QUIC (транспорт)
- Перо — инструмент для письма
- Лёгкость и элегантность

## Ключевые характеристики

- **Тип:** P2P мессенджер с WebRTC
- **Ядро:** Распределённый кластер брокеров для signaling и fallback relay
- **Идентификация:** ed25519 public key (32 bytes)
- **Транспорт до ядра:** QUIC (quic-go)
- **Сериализация:** Protobuf
- **Кластеризация:** memberlist (gossip protocol)
- **Клиенты:** TUI (Bubble Tea), Desktop (Wails)

## Архитектура ядра

```
┌─────────────────────────────────────────────────────────────────┐
│                        QUILL CORE CLUSTER                       │
│  ┌─────────┐    ┌─────────┐    ┌─────────┐                     │
│  │ Node 1  │◄──►│ Node 2  │◄──►│ Node 3  │  (memberlist)       │
│  └────┬────┘    └────┬────┘    └────┬────┘                     │
│       │              │              │                           │
│   connMap: pubkey → nodes (gossip propagation)                 │
│   Роутинг: получил → обогатил from_pubkey → отправил всем      │
│            нодам где есть получатель                           │
└───────┼──────────────┼──────────────┼───────────────────────────┘
        │ QUIC         │ QUIC         │ QUIC
        │              │              │
   ┌────┴────┐    ┌────┴────┐    ┌────┴────┐
   │Client A │    │Client B │    │Client C │
   │ed25519  │    │ed25519  │    │ed25519  │
   └─────────┘    └─────────┘    └─────────┘
```

## Принципы ядра

1. **Stateless:** Ядро не хранит сообщения, только роутит
2. **Максимальный throughput:** ACK/retry на клиентах, не на ядре
3. **Гарантия identity:** Ядро заполняет `from_pubkey` — получатель уверен в отправителе
4. **Отказоустойчивость:** Клиент подключается к 3 нодам, сообщение доставляется через все
5. **Идемпотентность:** Дедупликация на клиентах по nonce

## Аутентификация

1. Клиент подключается к ноде по QUIC (TLS)
2. Нода отправляет challenge (random bytes, ≥128 бит энтропии)
3. Клиент подписывает challenge своим ed25519 private key
4. Нода верифицирует подпись — теперь знает pubkey клиента
5. Все сообщения от этого соединения помечаются этим pubkey

## Протокол ядра (минимальный)

```protobuf
// proto/core/v1/envelope.proto

syntax = "proto3";
package quill.core.v1;
option go_package = "github.com/quill-im/quill/pkg/proto/core/v1";

// Envelope — единственный тип сообщения который понимает ядро.
// Ядро не заглядывает в payload — это чёрный ящик.
message Envelope {
  // Публичный ключ получателя (32 bytes ed25519)
  bytes to_pubkey = 1;

  // Публичный ключ отправителя (32 bytes ed25519)
  // Заполняется ЯДРОМ на основе аутентификации соединения.
  // Клиент НЕ может подделать это поле.
  bytes from_pubkey = 2;

  // Уникальный идентификатор для дедупликации на клиенте.
  // Клиент хранит кеш последних N nonce и отбрасывает дубли.
  uint64 nonce = 3;

  // Непрозрачный payload — ядро не парсит.
  // Содержит зашифрованное клиентское сообщение.
  bytes payload = 4;
}
```

## Клиентский протокол (внутри payload)

```protobuf
// proto/client/v1/message.proto

syntax = "proto3";
package quill.client.v1;
option go_package = "github.com/quill-im/quill/pkg/proto/client/v1";

// ClientMessage — сообщение между клиентами.
// Передаётся внутри Envelope.payload в зашифрованном виде.
message ClientMessage {
  enum Type {
    TYPE_UNSPECIFIED = 0;

    // Установка E2E шифрования
    TYPE_HANDSHAKE_INIT = 1;
    TYPE_HANDSHAKE_RESP = 2;

    // Обычные сообщения
    TYPE_TEXT = 10;
    TYPE_FILE_META = 11;
    TYPE_FILE_CHUNK = 12;

    // Подтверждения
    TYPE_ACK = 20;

    // WebRTC signaling
    TYPE_WEBRTC_OFFER = 30;
    TYPE_WEBRTC_ANSWER = 31;
    TYPE_WEBRTC_CANDIDATE = 32;
  }
  Type type = 1;

  // ID сообщения для ACK
  uint64 msg_id = 2;

  // Timestamp отправки (unix ms)
  int64 timestamp = 3;

  // Type-specific payload
  bytes content = 4;
}

message HandshakeInit {
  bytes x25519_public_key = 1;
}

message HandshakeResp {
  bytes x25519_public_key = 1;
  bytes encrypted_ack = 2;
}

message TextContent {
  string text = 1;
  uint64 reply_to_msg_id = 2;
}

message WebRTCOffer {
  string sdp = 1;
}

message WebRTCAnswer {
  string sdp = 1;
}

message WebRTCCandidate {
  string candidate = 1;
  string sdp_mid = 2;
  uint32 sdp_mline_index = 3;
}
```

## E2E шифрование между клиентами

1. Клиент A хочет написать клиенту B
2. A генерирует ephemeral X25519 keypair
3. A отправляет HANDSHAKE_INIT с X25519 public key (через ядро)
4. B получает, генерирует свой ephemeral X25519 keypair
5. B вычисляет shared secret: X25519(B_private, A_public)
6. B отправляет HANDSHAKE_RESP с public key + encrypted ack
7. A вычисляет тот же shared secret: X25519(A_private, B_public)
8. Дальнейшие сообщения шифруются ChaCha20-Poly1305

**Важно:** Это шифрование ПОВЕРХ TLS до ядра. Ядро не может прочитать payload.

## WebRTC интеграция

1. Клиенты обмениваются через ядро: OFFER → ANSWER → CANDIDATES
2. После установки WebRTC — общаются напрямую (P2P)
3. Ядро как fallback если P2P невозможен
4. STUN/TURN: публичные сервера, с возможностью кастомных

## Структура монорепозитория

```
quill/
├── cmd/
│   ├── quill-core/           # Ядро кластера
│   │   └── main.go
│   ├── quill-tui/            # TUI клиент
│   │   └── main.go
│   └── quill-desktop/        # Wails клиент
│       ├── main.go
│       └── frontend/
│
├── internal/
│   ├── core/                 # Логика ядра
│   │   ├── server.go
│   │   ├── auth.go
│   │   ├── router.go
│   │   ├── cluster.go
│   │   └── connmap.go
│   │
│   ├── client/               # Общая логика клиента
│   │   ├── connection.go
│   │   ├── auth.go
│   │   ├── crypto.go
│   │   ├── protocol.go
│   │   ├── dedup.go
│   │   ├── retry.go
│   │   └── webrtc.go
│   │
│   ├── tui/                  # TUI специфичный код
│   │   ├── app.go
│   │   ├── chat.go
│   │   ├── list.go
│   │   ├── input.go
│   │   └── styles.go
│   │
│   └── desktop/              # Desktop специфичный код
│       ├── app.go
│       └── bindings.go
│
├── pkg/
│   └── proto/                # Сгенерированный Go код
│       ├── core/
│       │   └── v1/
│       └── client/
│           └── v1/
│
├── proto/                    # .proto исходники
│   ├── core/
│   │   └── v1/
│   │       └── envelope.proto
│   └── client/
│       └── v1/
│           └── message.proto
│
├── docs/
│   ├── PROJECT.md
│   ├── GO_STYLE.md
│   └── adr/
│       ├── template.md
│       └── 0001-quic-transport.md
│
├── scripts/
│   ├── proto-gen.sh
│   └── dev-cluster.sh
│
├── configs/
│   ├── core.yaml
│   └── client.yaml
│
├── .claude/
│   └── commands/
│
├── .beads/
│
├── go.mod
├── go.sum
├── Makefile
├── README.md
└── .gitignore
```
