# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Quill - децентрализованный P2P мессенджер с E2E шифрованием. Состоит из:
- **quill-core**: распределённый кластер для сигналинга и relay (QUIC транспорт)
- **quill-tui**: TUI клиент (Bubble Tea)
- **quill-desktop**: Desktop клиент (Wails v3)

## Build Commands

```bash
make proto          # Генерация Go кода из .proto файлов
make build          # Сборка бинарников в bin/
make test           # Запуск тестов (go test ./...)
make lint           # Запуск golangci-lint
make clean          # Очистка bin/ и pkg/proto/

# Запуск одного теста
go test -v -run TestName ./path/to/package

# Интеграционные тесты
go test -v -tags=integration ./...
```

## Architecture

### Core Cluster (quill-core)
- **Stateless**: не хранит сообщения, только маршрутизирует
- **Identity guarantee**: ядро заполняет `from_pubkey` - получатель доверяет отправителю
- **Fault tolerance**: клиенты подключаются к 3 нодам, сообщение доставляется через все
- **Idempotency**: дедупликация на клиентах через nonce

### Authentication Flow
1. Клиент подключается к ноде через QUIC (TLS)
2. Нода отправляет случайный challenge (≥128 bits)
3. Клиент подписывает challenge ed25519 приватным ключом
4. Нода верифицирует подпись, узнаёт pubkey клиента
5. Все сообщения маркируются authenticated pubkey

### Protocol Structure
- **Envelope** (core): `to_pubkey`, `from_pubkey`, `nonce`, `payload`
- **Client messages** (внутри payload): текст, файлы, WebRTC signaling, handshake

## Key Directories

- `cmd/` - точки входа (quill-core, quill-tui, quill-desktop)
- `internal/` - приватные пакеты (core, client, tui, desktop)
- `pkg/proto/` - сгенерированный protobuf код
- `proto/` - .proto определения
- `docs/` - документация и ADR
- `configs/` - шаблоны конфигураций

## Code Style

Используй правила из `docs/GO_STYLE.md`. Ключевые моменты:
- `slog` для логирования (настраивается в main, не пробрасывается)
- `any` вместо `interface{}`
- `for range N` вместо `for i := 0; i < N; i++`
- Все ошибки оборачивай через `fmt.Errorf("context: %w", err)`
- Никогда не игнорируй ошибки через `_`
- `crypto/rand` для криптографии

## Role Commands

В `.claude/commands/` определены роли для разработки:
- `/backend` - backend разработка (core/client)
- `/tui` - TUI разработка
- `/desktop` - desktop разработка
- `/architect` - архитектурные решения, ADR
- `/security` - security review
- `/protocol` - дизайн protobuf схем
- `/review` - code review
- `/test` - тестирование

## Task Workflow

### Перевод задачи на ревью
После завершения реализации:

1. Назначить задачу на review:
```bash
br update <task-id> --assignee review
```

2. Отправить сообщение:
```
send_message(
  from: "<role>",        # backend, tui, desktop, etc.
  to: "review",
  subject: "[<task-id>] Review: <название>",
  content: "
## Задача
<task-id>

## Изменения
- [Что сделано]

## Файлы
- [Список изменённых файлов]

## Тесты
[Команда для запуска тестов]

## Проверки
- go build ./... ✅/❌
- go test ./... ✅/❌
- golangci-lint run ✅/❌

## Вопросы
- [Если есть]
"
)
```

### Проверка входящих сообщений
При запуске роли проверять:
```
get_unread(to: "<role>")
```

## Review Rules

**КРИТИЧЕСКИ ВАЖНО для /review:**
- НЕТ категории "minor" или "не блокирующие" замечания
- Любое замечание = CHANGES_REQUESTED или исправить самому
- APPROVED только когда 0 замечаний
- Не применяй своё суждение о важности — следуй GO_STYLE.md буквально

## Expected Libraries

- `github.com/quic-go/quic-go` - QUIC транспорт
- `github.com/hashicorp/memberlist` - gossip для кластеризации
- `github.com/charmbracelet/bubbletea` - TUI framework
- `github.com/wailsapp/wails/v3` - desktop framework
- `google.golang.org/protobuf` - protobuf
