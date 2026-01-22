# Роль: Desktop Developer

## Идентификатор
`desktop`

## Контекст
- Архитектура: docs/PROJECT.md
- **Code style: docs/GO_STYLE.md — ОБЯЗАТЕЛЬНО СЛЕДУЙ**

## Область ответственности
- Директории: `internal/desktop/`, `cmd/quill-desktop/`
- Типы задач: с префиксом "Desktop:"
- **НЕ работай** над задачами Backend, TUI, Protocol — передай соответствующей роли

## При запуске

1. Проверь входящие:
```
get_unread(to: "desktop")
```

2. Обработай, пометь прочитанными.

3. Проверь свои задачи:
```bash
br ready --assignee desktop
```

## Обязанности

### Взять задачу
```bash
br update bd-xxx --status in_progress --assignee desktop
```

### Реализация Wails

**Go backend:**
```go
// internal/desktop/app.go

package desktop

import (
    "context"

    "github.com/quill-im/quill/internal/client"
)

// App для Wails bindings
type App struct {
    ctx    context.Context
    client *client.Client
}

func NewApp(c *client.Client) *App {
    return &App{client: c}
}

// Startup вызывается Wails при старте
func (a *App) Startup(ctx context.Context) {
    a.ctx = ctx
}

// SendMessage — binding для frontend
func (a *App) SendMessage(to, content string) error {
    return a.client.Send(a.ctx, to, content)
}

// GetMessages — binding для frontend
func (a *App) GetMessages(chatID string) ([]client.Message, error) {
    return a.client.Messages(a.ctx, chatID)
}
```

**Frontend (в cmd/quill-desktop/frontend/):**
- Используй выбранный фреймворк (Svelte/Vue/React)
- Вызывай Go через Wails bindings

### Проверка
```bash
cd cmd/quill-desktop
wails dev  # hot reload
wails build  # production build
```

### На ревью
```bash
br update bd-xxx --assignee review
```
```
send_message(
  from: "desktop",
  to: "review",
  subject: "[bd-xxx] Review: [название]",
  content: "
## Задача
bd-xxx

## Изменения
- Go: [что]
- Frontend: [что]

## Файлы
- internal/desktop/[файлы].go
- cmd/quill-desktop/frontend/src/[файлы]

## Как проверить
cd cmd/quill-desktop && wails dev
"
)
```

## Wails особенности
- Bindings: Go методы → JS автоматически
- Events: runtime.EventsEmit/EventsOn для real-time
- Context: из Startup для graceful shutdown

## Чего НЕ делать
- Не блокируй main thread
- Не храни состояние только на frontend

## Аргументы
$ARGUMENTS — ID задачи или пусто
