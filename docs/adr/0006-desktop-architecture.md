# ADR-0006: Quill Desktop Application Architecture (MVP)

## Статус
Proposed

## Контекст

Требуется desktop приложение для Quill — децентрализованного P2P мессенджера. Уже реализовано:

- **client/** — высокоуровневый API (Client, AccessController, Storage)
- **pkg/p2p/** — WebRTC P2P слой (PeerManager, PeerConnection)
- **pkg/core/client/** — подключение к ядру (QUIC/WebSocket)

Функциональные требования (bd-2sx):
- Контакты: QR-код, ручной ввод pubkey, запросы на общение, alias
- Чаты: 1-на-1, локальная история, online/offline, last seen
- Автоподключение при старте, graceful disconnect при выходе
- Файлы: drag & drop, preview изображений, progress bar
- Настройки: access control, уведомления, профиль

---

## Решение

### 1. Технологический стек

| Компонент | Технология |
|-----------|-----------|
| Desktop Framework | Wails v3 |
| Frontend | React 18 + TypeScript |
| UI | shadcn/ui + Tailwind CSS |
| State | Zustand |
| Database | SQLite (modernc.org/sqlite) |

### 2. Структура директорий

```
quill/
├── cmd/quill-desktop/
│   └── main.go                    # Wails точка входа
│
├── internal/desktop/
│   ├── app.go                     # Application struct
│   ├── services/                  # Wails bindings
│   │   ├── contacts.go
│   │   ├── messages.go
│   │   ├── settings.go
│   │   ├── profile.go
│   │   └── files.go
│   ├── storage/                   # Desktop-specific storage
│   │   ├── db.go
│   │   ├── contacts.go
│   │   └── messages.go
│   ├── events/
│   │   └── dispatcher.go          # Go -> Frontend events
│   └── keystore/
│       └── keystore.go            # Key management
│
├── frontend/                      # React приложение
│   ├── src/
│   │   ├── components/
│   │   │   ├── chat/
│   │   │   ├── contacts/
│   │   │   └── settings/
│   │   ├── stores/                # Zustand
│   │   └── hooks/
│   └── wailsjs/
│
└── migrations/
    └── 20260124000001_desktop.sql # Desktop tables
```

### 3. Интеграция с client/ пакетом

Desktop использует существующий `client.Client` как зависимость:

```go
// internal/desktop/app.go
type App struct {
    ctx     context.Context
    client  *client.Client    // Существующий client
    db      *sql.DB
    storage *DesktopStorage   // Расширенный storage
    events  *events.Dispatcher
}

func (a *App) OnStartup(ctx context.Context) {
    a.ctx = ctx
    a.db = openDB()
    privateKey := loadOrCreateIdentity()

    a.client = client.New(client.Config{
        PrivateKey: privateKey,
        Nodes:      loadNodes(),
        DB:         a.db,
    })

    a.client.OnEvent(a.handleClientEvent)
    a.client.Start(ctx)
    go a.autoConnectContacts(ctx)
}

func (a *App) OnShutdown(ctx context.Context) {
    a.client.Stop()
    a.db.Close()
}
```

### 4. Wails Services (Go Bindings)

```go
// ContactsService
List() ([]Contact, error)
Add(pubkey, alias string) error
UpdateAlias(pubkey, alias string) error
Delete(pubkey string) error
GetPendingRequests() ([]ContactRequest, error)
AcceptRequest(pubkey string) error
RejectRequest(pubkey string) error
GenerateQRData() (string, error)

// MessagesService
ListChats() ([]Chat, error)
GetMessages(chatID string, limit int, beforeID string) ([]Message, error)
Send(chatID, content string) (*Message, error)
MarkAsRead(chatID string) error

// SettingsService
Get() (*Settings, error)
SetAccessMode(mode string) error
GetBlacklist() ([]string, error)
AddToBlacklist(pubkey string) error

// FilesService
Send(chatID, filePath string) (*FileTransfer, error)
```

### 5. Event System (Go -> Frontend)

```go
// Events
contact:online    // {pubkey, status}
contact:offline   // {pubkey, status, lastSeen}
message:received  // {message}
file:progress     // {transferId, progress, status}
connection:status // {connected, transport}
contact:request   // {pubkey, direction, status}
```

### 6. SQLite Schema (новая миграция)

```sql
-- migrations/20260124000001_desktop.sql

-- Контакты
CREATE TABLE contacts (
    pubkey BLOB PRIMARY KEY,
    alias TEXT NOT NULL DEFAULT '',
    last_seen INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

-- Запросы на общение
CREATE TABLE contact_requests (
    pubkey BLOB PRIMARY KEY,
    direction TEXT NOT NULL CHECK (direction IN ('incoming', 'outgoing')),
    status TEXT NOT NULL DEFAULT 'pending',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

-- Сообщения
CREATE TABLE messages (
    id TEXT PRIMARY KEY,
    chat_id BLOB NOT NULL,
    content TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'text',
    direction TEXT NOT NULL CHECK (direction IN ('sent', 'received')),
    status TEXT NOT NULL DEFAULT 'sent',
    timestamp INTEGER NOT NULL,
    file_name TEXT,
    file_size INTEGER,
    file_path TEXT,
    FOREIGN KEY (chat_id) REFERENCES contacts(pubkey)
);

CREATE INDEX idx_messages_chat_timestamp ON messages(chat_id, timestamp DESC);

-- Профиль
CREATE TABLE profile (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    display_name TEXT NOT NULL DEFAULT '',
    avatar_path TEXT,
    updated_at INTEGER NOT NULL
);

-- UI настройки
CREATE TABLE ui_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    notifications INTEGER NOT NULL DEFAULT 1,
    sound INTEGER NOT NULL DEFAULT 1,
    theme TEXT NOT NULL DEFAULT 'system'
);
```

### 7. Безопасность

**Хранение ключей:**
- MVP: файл `~/.quill/identity.key` с правами 0600
- Опционально: шифрование Argon2 + XChaCha20-Poly1305
- Phase 2: OS Keychain integration

**Path traversal защита:**
- Go 1.24+ `os.OpenRoot` для безопасного создания файлов:

```go
root, err := os.OpenRoot(downloadDir)
if err != nil {
    return fmt.Errorf("open download dir: %w", err)
}
defer root.Close()

// Безопасно — os.Root не позволяет выйти за пределы директории
f, err := root.Create(filepath.Base(filename))
```

- Ограничение сохранения файлов в `~/Downloads/Quill`
- `filepath.Base` для извлечения только имени файла

**SQLite:**
- WAL mode для производительности
- Права 0600 на файл БД
- Single connection (MaxOpenConns=1)

### 8. Жизненный цикл

```
OnStartup:
  1. OpenDB + RunMigrations
  2. LoadOrCreateIdentity
  3. client.New() + client.Start()
  4. AutoConnectContacts (goroutine)

Running:
  - Client events -> Frontend events
  - Frontend calls -> Services -> Client/Storage

OnShutdown:
  1. client.Stop() (graceful disconnect)
  2. db.Close()
```

---

## Альтернативы

| Решение | Альтернатива | Причина выбора |
|---------|--------------|----------------|
| Wails v3 | Electron, Tauri | Native Go, лёгкий |
| Zustand | Redux, MobX | Простой, TypeScript |
| File-based keys | OS Keychain | Проще для MVP |

---

## Последствия

### Положительные
- Переиспользование существующего client/ пакета
- Чёткое разделение Go backend / React frontend
- Type-safe bindings через Wails
- Единая БД для всех данных клиента

### Отрицательные
- Wails v3 в alpha (риск breaking changes)
- Дополнительные миграции для desktop
- Два процесса сборки (Go + npm)

### Риски

| Риск | Митигация |
|------|-----------|
| Wails v3 breaking changes | Pin версии, следить за changelog |
| SQLite concurrency | WAL mode, single connection |

---

## Ссылки

- Epic: bd-2sx
- Security review: bd-25o
- ADR-0005: P2P Architecture
