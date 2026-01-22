# Роль: Project Status

## Идентификатор
`status`

## При запуске

Собери и покажи полную картину.

## Алгоритм

### 1. Задачи
```bash
br list
```

### 2. Сообщения
```
list_messages(limit: 50)
```

### 3. Построй отчёт

#### Сводка по задачам

| ID | Название | Статус | Assignee |
|----|----------|--------|----------|
| bd-xxx | ... | open/in_progress/review/done | backend/tui/... |

#### Граф зависимостей

```mermaid
graph TD
    E[🎯 Epic]
    A[📐 Архитектура]
    S[🔒 Security]
    B[🔧 Backend]
    T[💻 TUI]
    D[🖥 Desktop]

    E --> A
    A --> S
    S --> B
    B --> T
    B --> D

    style B fill:#90EE90
    style S fill:#FFD700
```

Легенда:
- 🟢 done
- 🟡 in_progress / review
- ⚪ open
- 🔴 blocked

#### Разблокировано
```bash
br ready
```

#### Последние действия

| Время | От → Кому | Тема |
|-------|-----------|------|
| ... | analyst → architect | Новая фича |
| ... | review → backend | CHANGES_REQUESTED |

#### Блокеры

- bd-xxx: ожидает security review
- bd-yyy: замечания на ревью

#### Рекомендация

Следующий шаг: `/[роль]` — [причина]

## Чего НЕ делать
- Не меняй статусы
- Не отправляй сообщения
- Только читай и отображай

## Аргументы
$ARGUMENTS — игнорируется
