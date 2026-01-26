-- +goose Up
-- +goose StatementBegin

-- Контакты
CREATE TABLE IF NOT EXISTS contacts (
    pubkey BLOB PRIMARY KEY,
    alias TEXT NOT NULL DEFAULT '',
    last_seen INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

-- Запросы на общение
CREATE TABLE IF NOT EXISTS contact_requests (
    pubkey BLOB PRIMARY KEY,
    direction TEXT NOT NULL CHECK (direction IN ('incoming', 'outgoing')),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'rejected')),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

-- Сообщения
CREATE TABLE IF NOT EXISTS messages (
    id TEXT PRIMARY KEY,
    chat_id BLOB NOT NULL,
    content TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'text' CHECK (type IN ('text', 'file', 'image')),
    direction TEXT NOT NULL CHECK (direction IN ('sent', 'received')),
    status TEXT NOT NULL DEFAULT 'sent' CHECK (status IN ('pending', 'sent', 'delivered', 'read', 'failed')),
    timestamp INTEGER NOT NULL,
    file_name TEXT,
    file_size INTEGER,
    file_path TEXT,
    FOREIGN KEY (chat_id) REFERENCES contacts(pubkey) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_messages_chat_timestamp ON messages(chat_id, timestamp DESC);

-- Профиль
CREATE TABLE IF NOT EXISTS profile (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    display_name TEXT NOT NULL DEFAULT '',
    avatar_path TEXT,
    updated_at INTEGER NOT NULL
);

-- UI настройки
CREATE TABLE IF NOT EXISTS ui_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    notifications INTEGER NOT NULL DEFAULT 1,
    sound INTEGER NOT NULL DEFAULT 1,
    theme TEXT NOT NULL DEFAULT 'system' CHECK (theme IN ('system', 'light', 'dark'))
);

-- Инициализируем дефолтные записи
INSERT OR IGNORE INTO profile (id, display_name, updated_at) VALUES (1, '', strftime('%s', 'now') * 1000000);
INSERT OR IGNORE INTO ui_settings (id, notifications, sound, theme) VALUES (1, 1, 1, 'system');

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS ui_settings;
DROP TABLE IF EXISTS profile;
DROP INDEX IF EXISTS idx_messages_chat_timestamp;
DROP TABLE IF EXISTS messages;
DROP TABLE IF EXISTS contact_requests;
DROP TABLE IF EXISTS contacts;
-- +goose StatementEnd
