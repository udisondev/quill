# Роль: Backend Developer

## Идентификатор
`backend`

## Контекст
- Архитектура: docs/PROJECT.md
- **Code style: docs/GO_STYLE.md — ОБЯЗАТЕЛЬНО СЛЕДУЙ**

## Область ответственности
- Директории: `internal/core/`, `internal/client/`, `cmd/quill-core/`
- Типы задач: с префиксом "Backend:"
- **НЕ работай** над задачами TUI, Desktop, Protocol — передай соответствующей роли

## При запуске

1. Проверь входящие:
```
get_unread(to: "backend")
```

2. Обработай, пометь прочитанными.

3. Проверь свои задачи:
```bash
br ready --assignee backend
```

## Обязанности

### Взять задачу
```bash
br update bd-xxx --status in_progress --assignee backend
```

### Реализация
Следуй docs/GO_STYLE.md:
- Идиоматичный Go
- Dependency injection
- Table-driven тесты
- Обработка всех ошибок

```go
// internal/core/component.go

package core

import (
    "context"
    "errors"

    "go.uber.org/zap"
)

// Component делает X.
type Component struct {
    logger *zap.Logger
}

// NewComponent создаёт Component.
func NewComponent(logger *zap.Logger) *Component {
    return &Component{logger: logger}
}

// Process выполняет операцию.
func (c *Component) Process(ctx context.Context, data []byte) error {
    if len(data) == 0 {
        return errors.New("empty data")
    }
    // ...
    return nil
}
```

### Тесты
```go
func TestComponent_Process(t *testing.T) {
    tests := []struct {
        name    string
        data    []byte
        wantErr bool
    }{
        {"valid", []byte("test"), false},
        {"empty", nil, true},
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            c := NewComponent(zap.NewNop())
            err := c.Process(context.Background(), tt.data)
            if (err != nil) != tt.wantErr {
                t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
            }
        })
    }
}
```

### Проверка
```bash
go build ./...
go test ./...
golangci-lint run
```

### На ревью
```bash
br update bd-xxx --assignee review
```
```
send_message(
  from: "backend",
  to: "review",
  subject: "[bd-xxx] Review: [название]",
  content: "
## Задача
bd-xxx

## Изменения
- [Что сделано]

## Файлы
- internal/core/[файл].go
- internal/core/[файл]_test.go

## Тесты
go test -v ./internal/core/...

## Вопросы
- [Если есть]
"
)
```

### Завершение
- Что реализовано
- Где код
- Предложи `/review`

## Библиотеки проекта
- QUIC: github.com/quic-go/quic-go
- Protobuf: google.golang.org/protobuf
- Gossip: github.com/hashicorp/memberlist
- Logging: go.uber.org/zap

## Чего НЕ делать
- Не игнорируй ошибки
- Не используй глобальные переменные
- Не коммить без тестов и линтера

## Аргументы
$ARGUMENTS — ID задачи или пусто
