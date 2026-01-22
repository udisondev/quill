# Quill Go Code Style Guide

Этот документ содержит правила и рекомендации по написанию идиоматичного Go кода.
Основан на: [Effective Go](https://go.dev/doc/effective_go), [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments), [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md).

---

## Содержание

- [Форматирование](#форматирование)
- [Именование](#именование)
- [Структура кода](#структура-кода)
- [Объявление переменных](#объявление-переменных)
- [Обработка ошибок](#обработка-ошибок)
- [Context](#context)
- [Функции](#функции)
- [Receivers](#receivers)
- [Интерфейсы](#интерфейсы)
- [Concurrency](#concurrency)
- [Performance](#performance)
- [Инициализация](#инициализация)
- [Testing](#testing)
- [Документация](#документация)
- [Линтеры](#линтеры)

---

## Форматирование

- **Всегда используй `gofmt`** — он решает большинство вопросов форматирования
- Используй `goimports` — он также управляет импортами
- Табы для отступов, пробелы только если необходимо
- Нет жёсткого лимита длины строки, но избегай неудобно длинных строк

---

## Именование

### Общие принципы

- Используй **MixedCaps** или **mixedCaps**, никогда snake_case
- Короткие имена для локальных переменных: `c` вместо `lineCount`, `i` вместо `sliceIndex`
- Чем дальше переменная от объявления — тем описательнее имя
- Для receiver'ов достаточно 1-2 буквы: `c` для `Client`, не `this`, `self`, `me`
- Будь консистентен: если receiver `c` в одном методе, не делай его `cl` в другом

### Инициализмы и акронимы

```go
// Правильно
var userID string    // не UserId
var httpClient       // не HttpClient
var xmlHTTPRequest   // не XmlHttpRequest
urlPony или URLPony  // не Urlpony
```

### Пакеты

```go
// Правильно — короткие, lowercase, одно слово
package user
package httputil

// Неправильно
package userService    // mixedCaps
package http_util      // snake_case
package util           // бессмысленное имя
package common         // бессмысленное имя
package misc           // бессмысленное имя
package api            // слишком общее
package types          // слишком общее
```

- Имя пакета = имя директории
- Не повторяй имя пакета в экспортируемых именах: `chubby.File`, не `chubby.ChubbyFile`

### Getters/Setters

```go
// Правильно
func (u *User) Name() string        // getter без Get
func (u *User) SetName(name string) // setter с Set

// Неправильно
func (u *User) GetName() string
```

### Интерфейсы

- Однометодные интерфейсы: имя метода + суффикс `-er`
- `Reader`, `Writer`, `Closer`, `Formatter`, `Stringer`

---

## Структура кода

### Импорты

```go
package main

import (
    // Стандартная библиотека — первая группа
    "context"
    "fmt"
    "os"

    // Внешние пакеты — вторая группа
    "github.com/pkg/errors"
    "go.uber.org/zap"

    // Внутренние пакеты проекта — третья группа
    "myproject/internal/config"
)
```

- Избегай переименования импортов, кроме случаев коллизий
- При коллизии переименовывай более локальный/проектный импорт
- `import .` только в тестах при циклических зависимостях
- `import _` только в main пакете или тестах

### Группировка деклараций

```go
// Группируй связанные декларации
const (
    defaultPort = 8080
    defaultHost = "localhost"
)

var (
    ErrNotFound = errors.New("not found")
    ErrTimeout  = errors.New("timeout")
)

// Не группируй несвязанные
const defaultPort = 8080
var config *Config
```

### Порядок функций

1. Экспортируемые функции сначала
2. Функции группируются по receiver
3. Функции в логическом порядке вызова

---

## Объявление переменных

### Предпочитай короткое объявление

```go
// Правильно — для локальных переменных
s := "hello"
i := 42
user := NewUser()

// Правильно — var для zero values
var s string
var users []User
var config *Config
```

### Слайсы

```go
// Правильно — nil slice
var t []string

// Неправильно (кроме случаев JSON encoding)
t := []string{}
```

**Важно:** `nil` slice и пустой slice функционально эквивалентны (`len` и `cap` = 0), но при JSON encoding: `nil` → `null`, `[]string{}` → `[]`

### Преаллокация

```go
// Если знаешь размер — указывай capacity
users := make([]User, 0, len(input))
cache := make(map[string]int, expectedSize)
```

---

## Обработка ошибок

### Основные принципы

- **Никогда не игнорируй ошибки через `_`**
- Не используй panic для обычной обработки ошибок
- Проверяй ошибки, обрабатывай или возвращай
- Если возвращается только ошибка — используй `if err :=`

```go
// Правильно
if err := doSomething(); err != nil {
    return fmt.Errorf("do something: %w", err)
}
```

### Error strings

```go
// Правильно — lowercase, без пунктуации в конце
fmt.Errorf("something bad")
fmt.Errorf("connection failed: %w", err)

// Неправильно
fmt.Errorf("Something bad.")  // капитализация + точка
```

### Error wrapping

```go
// Всегда оборачивай ошибки с указанием контекста
return fmt.Errorf("get user %d: %w", id, err)

// Неправильно — "failed to" избыточно
return fmt.Errorf("failed to get user: %w", err)
```

### Выбор типа ошибки

1. Простая ошибка без доп. информации → `errors.New`
2. Клиенту нужно определять тип ошибки → кастомный тип + `Error()`
3. Пробрасываешь ошибку с контекстом → `fmt.Errorf` с `%w`

### Error naming

```go
// Экспортируемые sentinel errors
var ErrNotFound = errors.New("not found")
var ErrInvalidInput = errors.New("invalid input")

// Неэкспортируемые
var errInternal = errors.New("internal error")
```

### Indent Error Flow

```go
// Правильно — ранний return, минимальная вложенность
if err != nil {
    return err
}
// normal code

// Неправильно
if err != nil {
    // error handling
} else {
    // normal code
}
```

### Handle Errors Once

```go
// Правильно — обработай ИЛИ верни, не оба
if err != nil {
    slog.Error("operation failed", "error", err)
    return // или return err, но не оба
}

// Неправильно — дублирование
if err != nil {
    slog.Error("operation failed", "error", err)
    return err  // ошибка залогирована И возвращена
}
```

---

## Context

```go
// Правильно — context первым параметром
func DoSomething(ctx context.Context, userID int) error

// Неправильно — context в середине или как поле структуры
func DoSomething(userID int, ctx context.Context) error
type Service struct {
    ctx context.Context  // не храни в структуре
}
```

- Не добавляй Context в структуру — передавай в каждый метод
- Используй `context.Background()` только если уверен, что Context не нужен
- Context'ы иммутабельны — можно передавать один ctx нескольким вызовам

---

## Функции

### Multiple Return Values

```go
// Используй для ошибок и ok-паттерна
func Lookup(key string) (value string, ok bool)
func Open(name string) (*File, error)
```

### Named Return Parameters

```go
// Правильно — когда добавляет ясности
func (f *Foo) Location() (lat, long float64, err error)

// Избегай если создаёт шум в godoc
func (n *Node) Parent() (node *Node) // плохо — повторение
func (n *Node) Parent() *Node        // лучше
```

### Naked Returns

- Только в коротких функциях (несколько строк)
- В средних/больших функциях — явные return values

### Defer

```go
// Правильно — defer сразу после открытия ресурса
f, err := os.Open(name)
if err != nil {
    return err
}
defer f.Close()
```

- Defer выполняется в LIFO порядке
- Аргументы вычисляются в момент defer, не в момент вызова

---

## Receivers

### Выбор pointer vs value receiver

**Используй pointer receiver когда:**
- Метод модифицирует receiver
- Структура содержит `sync.Mutex` или подобное
- Структура большая
- Сомневаешься — используй pointer

**Используй value receiver когда:**
- Receiver это map, func или chan
- Receiver это slice и метод не reslice/reallocate
- Маленькие иммутабельные структуры (как `time.Time`)
- Базовые типы: int, string

**Важно:** не смешивай типы receiver'ов для одного типа

---

## Интерфейсы

### Где объявлять

```go
// Правильно — интерфейс в пакете, который ИСПОЛЬЗУЕТ его
package consumer

type Thinger interface {
    Thing() bool
}

func Foo(t Thinger) string { ... }

// Неправильно — интерфейс в пакете, который РЕАЛИЗУЕТ его
package producer

type Thinger interface { Thing() bool }  // не делай так
func NewThinger() Thinger { ... }
```

- Не определяй интерфейсы "для моков" на стороне реализации
- Не определяй интерфейсы до их использования
- Возвращай конкретные типы, принимай интерфейсы

### Проверка соответствия интерфейсу

```go
// Compile-time проверка
var _ http.Handler = (*Handler)(nil)
var _ io.Reader = (*MyReader)(nil)
```

### Pointer to Interface

```go
// Почти никогда не нужен pointer на interface
func Process(r io.Reader)      // правильно
func Process(r *io.Reader)     // почти всегда неправильно
```

---

## Concurrency

### Goroutine Lifetimes

- Документируй когда и почему goroutine завершается
- Goroutine без явного завершения = потенциальная утечка

```go
// Правильно — понятно когда goroutine завершится
func (s *Server) Run(ctx context.Context) error {
    for {
        select {
        case <-ctx.Done():
            return ctx.Err()
        case req := <-s.requests:
            s.handle(req)
        }
    }
}
```

### Channel Size

```go
// Правильно — 0 (синхронный) или 1
ch := make(chan int)    // unbuffered
ch := make(chan int, 1) // buffered с размером 1

// Избегай больших буферов без обоснования
ch := make(chan int, 100) // почему 100?
```

### Synchronous Functions

- Предпочитай синхронные функции асинхронным
- Вызывающий может добавить concurrency сам через `go`
- Удалить concurrency на стороне вызывающего сложно/невозможно

### Zero-value Mutex

```go
// Правильно — zero value валиден
type Cache struct {
    mu    sync.Mutex
    items map[string]Item
}

// Не нужно инициализировать
c := &Cache{items: make(map[string]Item)}
```

---

## Performance

Оптимизация производительности в Go требует систематического подхода: сначала измерь, потом оптимизируй. Преждевременная оптимизация — корень всех зол.

### Три вопроса перед оптимизацией

1. **Нужно ли это вообще?** — можно ли убрать операцию полностью?
2. **Лучший ли это алгоритм?** — O(n) vs O(n²) важнее микрооптимизаций
3. **Лучшая ли это реализация?** — только после ответа на первые два вопроса

---

### Профилирование и бенчмаркинг

#### Написание бенчмарков

```go
func BenchmarkProcess(b *testing.B) {
    data := prepareTestData()

    b.ResetTimer() // сбрасываем таймер после подготовки

    for range b.N {
        Process(data)
    }
}

// С разными размерами входных данных
func BenchmarkProcessSizes(b *testing.B) {
    sizes := []int{10, 100, 1000, 10000}

    for _, size := range sizes {
        b.Run(fmt.Sprintf("size=%d", size), func(b *testing.B) {
            data := make([]int, size)
            b.ResetTimer()

            for range b.N {
                Process(data)
            }
        })
    }
}
```

#### Запуск бенчмарков

```bash
# Базовый запуск
go test -bench=. -benchmem

# С профилированием CPU и памяти
go test -bench=. -cpuprofile=cpu.prof -memprofile=mem.prof

# Несколько итераций для статистики
go test -bench=. -count=10 | tee results.txt
benchstat results.txt

# Сравнение двух версий
benchstat old.txt new.txt
```

#### Анализ профилей с pprof

```bash
# Интерактивный режим
go tool pprof cpu.prof
# Команды: top, list FuncName, web

# Web-интерфейс
go tool pprof -http=:8080 cpu.prof

# Для запущенного приложения (добавь import _ "net/http/pprof")
go tool pprof http://localhost:6060/debug/pprof/profile?seconds=30
```

---

### Escape Analysis и Stack Allocation

Переменные на stack аллоцируются и освобождаются бесплатно. Heap требует работы GC.

#### Анализ escape

```bash
go build -gcflags="-m" ./...
go build -gcflags="-m -m" ./...  # подробнее
```

#### Что вызывает escape на heap

```go
// 1. Возврат указателя на локальную переменную
func NewUser() *User {
    u := User{Name: "test"}  // escapes to heap
    return &u
}

// 2. Присваивание в interface{}
func Process(v any) { ... }
x := 42
Process(x)  // x escapes — boxing в interface

// 3. Слайс неизвестного размера
func makeSlice(n int) []byte {
    return make([]byte, n)  // escapes — размер неизвестен на compile time
}

// 4. Замыкания, захватывающие переменные
func closure() func() int {
    x := 42
    return func() int { return x }  // x escapes
}

// 5. Слишком большие объекты (>32KB по умолчанию)
func bigArray() {
    var arr [1 << 20]byte  // escapes — слишком большой для stack
    _ = arr
}
```

#### Как помочь компилятору

```go
// Передавай указатели вниз, не возвращай вверх
func ProcessUser(u *User) error {
    // u остаётся на stack вызывающего
    return nil
}

// Используй фиксированные размеры где возможно
func process() {
    buf := make([]byte, 0, 1024)  // известный размер — может остаться на stack
    // ...
}
```

---

### sync.Pool

Переиспользование объектов для снижения давления на GC.

#### Когда использовать

- Частые аллокации короткоживущих объектов
- Объекты одинакового типа и размера
- Hot path с высоким throughput

#### Когда НЕ использовать

- Долгоживущие объекты
- Соединения к БД/сети (используй специализированные пулы)
- Объекты с разным размером

```go
var bufferPool = sync.Pool{
    New: func() any {
        return new(bytes.Buffer)
    },
}

func Process(data []byte) string {
    buf := bufferPool.Get().(*bytes.Buffer)
    defer func() {
        buf.Reset()  // ОБЯЗАТЕЛЬНО очищай перед возвратом
        bufferPool.Put(buf)
    }()

    buf.Write(data)
    return buf.String()
}

// Для слайсов — отдельный pool для каждого размера
var slice1KPool = sync.Pool{
    New: func() any {
        b := make([]byte, 1024)
        return &b
    },
}
```

---

### Выравнивание полей структур

Go выравнивает поля структур по их размеру, добавляя padding.

```go
// Неоптимально — 24 байта (padding между полями)
type Bad struct {
    a bool    // 1 byte + 7 padding
    b int64   // 8 bytes
    c bool    // 1 byte + 7 padding
}

// Оптимально — 16 байт (поля от больших к маленьким)
type Good struct {
    b int64   // 8 bytes
    a bool    // 1 byte
    c bool    // 1 byte + 6 padding
}
```

#### Проверка выравнивания

```bash
# Встроенный анализатор
go vet -fieldalignment ./...

# Через golangci-lint
golangci-lint run --enable=fieldalignment
```

#### Правило: располагай поля от больших к маленьким

```go
type Optimized struct {
    // 8 bytes
    ptr    *Something
    slice  []byte      // внутренне: ptr + len + cap = 24 bytes
    str    string      // внутренне: ptr + len = 16 bytes
    int64  int64

    // 4 bytes
    int32  int32
    float32 float32

    // 2 bytes
    int16  int16

    // 1 byte
    byte1  byte
    bool1  bool
}
```

---

### Оптимизация строк

#### strings.Builder vs конкатенация

```go
// Плохо — O(n²) аллокаций
func concat(strs []string) string {
    result := ""
    for _, s := range strs {
        result += s  // каждый раз новая аллокация
    }
    return result
}

// Хорошо — O(n) с преаллокацией
func concat(strs []string) string {
    var totalLen int
    for _, s := range strs {
        totalLen += len(s)
    }

    var b strings.Builder
    b.Grow(totalLen)  // преаллокация

    for _, s := range strs {
        b.WriteString(s)
    }
    return b.String()
}
```

#### strconv vs fmt

```go
// Быстрее — специализированные функции
strconv.Itoa(i)
strconv.FormatInt(i, 10)
strconv.FormatFloat(f, 'f', -1, 64)
strconv.FormatBool(b)

// Медленнее — универсальный форматтер
fmt.Sprintf("%d", i)
fmt.Sprintf("%f", f)
fmt.Sprintf("%t", b)
```

#### Избегай лишних конвертаций

```go
// Плохо — конвертация на каждой итерации
for range b.N {
    w.Write([]byte("Hello world"))
}

// Хорошо — конвертация один раз
data := []byte("Hello world")
for range b.N {
    w.Write(data)
}
```

---

### Оптимизация слайсов и maps

#### Преаллокация

```go
// Если знаешь размер — указывай capacity
users := make([]User, 0, len(input))
cache := make(map[string]int, expectedSize)
```

#### Стратегия роста слайсов

Go увеличивает capacity слайса примерно в 2 раза до 1024 элементов, потом ~25%. Понимание этого помогает выбрать начальный capacity.

```go
// append() копирует данные при росте
// Преаллокация избегает копирований
result := make([]int, 0, len(input)*2)  // если ожидаем удвоение
```

#### copy() vs append() для объединения

```go
// append — проще, но может вызвать аллокацию
result := append(slice1, slice2...)

// copy — контролируемая аллокация
result := make([]byte, len(slice1)+len(slice2))
copy(result, slice1)
copy(result[len(slice1):], slice2)
```

#### Массивы вместо слайсов для фиксированных данных

```go
// Слайс — указатель + len + cap + данные на heap
var slice = []byte{1, 2, 3, 4}

// Массив — только данные, может быть на stack
var array = [4]byte{1, 2, 3, 4}
```

---

### Bounds Check Elimination (BCE)

Компилятор вставляет проверки границ при доступе к слайсам. Понимание BCE помогает писать код, где проверки устраняются.

#### Анализ BCE

```bash
go build -gcflags="-d=ssa/check_bce/debug=1" ./...
```

#### Паттерн раннего доступа

```go
// Компилятор не устранит проверки — доступ в разном порядке
func process(s []byte) {
    _ = s[0]  // bounds check
    _ = s[1]  // bounds check
    _ = s[2]  // bounds check
}

// Компилятор устранит лишние проверки
func process(s []byte) {
    _ = s[2]  // bounds check только здесь
    _ = s[1]  // уже проверено
    _ = s[0]  // уже проверено
}

// Явная проверка границ
func process(s []byte) {
    if len(s) < 3 {
        return
    }
    _ = s[0]  // no bounds check
    _ = s[1]  // no bounds check
    _ = s[2]  // no bounds check
}
```

#### Идиома `_ = slice[n-1]`

```go
func sum(s []int) int {
    if len(s) == 0 {
        return 0
    }
    _ = s[len(s)-1]  // hint компилятору — проверка один раз

    var total int
    for i := range len(s) {
        total += s[i]  // no bounds check
    }
    return total
}
```

---

### Function Inlining

Инлайнинг устраняет overhead вызова функции, копируя её тело в место вызова.

#### Бюджет инлайнинга

Go использует систему "стоимости" (~80 единиц). Простые функции инлайнятся автоматически.

```bash
# Проверка инлайнинга
go build -gcflags="-m=2" ./...
# "can inline" — функция может быть инлайнена
# "inlining call" — вызов был инлайнен
```

#### Что мешает инлайнингу

- Циклы for (кроме range)
- select, go
- defer (в некоторых случаях)
- Рекурсия
- Слишком большие функции

#### Паттерн fast path / slow path

```go
// Вся функция не инлайнится из-за сложного slow path
func getValue(key string) (int, bool) {
    if v, ok := cache[key]; ok {
        return v, true
    }
    // сложная логика загрузки...
    return loadFromDB(key)
}

// Fast path инлайнится, slow path — нет
func getValue(key string) (int, bool) {
    if v, ok := cache[key]; ok {
        return v, true
    }
    return getValueSlow(key)
}

func getValueSlow(key string) (int, bool) {
    // сложная логика
}
```

---

### Interface Boxing Costs

Присваивание конкретного типа в interface{} вызывает аллокацию.

```go
// Каждый вызов аллоцирует
func Process(v any) { ... }

for _, x := range largeSlice {
    Process(x)  // boxing на каждой итерации
}

// Лучше — конкретный тип
func ProcessInt(v int) { ... }

// Или generics
func Process[T any](v T) { ... }
```

#### Где interface{} дорог

```go
// fmt.Println использует ...any — каждый аргумент boxing
fmt.Println("value:", x, "count:", n)  // 4 аллокации

// В hot path используй structured logging или прямой вывод
slog.Info("processed", "value", x, "count", n)  // оптимизировано
```

---

### Garbage Collection

#### Настройка GOGC

`GOGC` — процент роста heap перед следующим GC (default=100).

```bash
# Реже GC, больше память
GOGC=200 ./myapp

# Чаще GC, меньше память
GOGC=50 ./myapp

# Отключить GC (только для тестов!)
GOGC=off ./myapp
```

#### GOMEMLIMIT (Go 1.19+)

Мягкий лимит памяти — GC старается не превышать.

```bash
GOMEMLIMIT=1GiB ./myapp
```

```go
// Программно
import "runtime/debug"
debug.SetMemoryLimit(1 << 30)  // 1 GiB
```

#### Снижение давления на GC

1. **Переиспользуй объекты** — sync.Pool
2. **Преаллоцируй** — указывай capacity
3. **Избегай escape** — передавай указатели вниз
4. **Минимизируй указатели в структурах** — GC сканирует их
5. **Используй массивы вместо слайсов** где размер известен

---

### Concurrency Performance

#### Worker pools

```go
func processWithPool(items []Item, workers int) []Result {
    jobs := make(chan Item, len(items))
    results := make(chan Result, len(items))

    // Запускаем воркеры
    var wg sync.WaitGroup
    for range workers {
        wg.Add(1)
        go func() {
            defer wg.Done()
            for item := range jobs {
                results <- process(item)
            }
        }()
    }

    // Отправляем задачи
    for _, item := range items {
        jobs <- item
    }
    close(jobs)

    // Ждём завершения и собираем результаты
    go func() {
        wg.Wait()
        close(results)
    }()

    var out []Result
    for r := range results {
        out = append(out, r)
    }
    return out
}
```

#### Оптимальный размер буфера канала

```go
// Unbuffered — синхронизация
ch := make(chan int)

// Buffered 1 — handoff без блокировки отправителя
ch := make(chan int, 1)

// Больший буфер — только если измерения показывают пользу
// Типичные значения: runtime.NumCPU() или размер batch
ch := make(chan int, runtime.NumCPU())
```

#### False sharing и cache line padding

```go
// Плохо — счётчики в соседних cache lines
type Counters struct {
    a int64  // эти поля могут быть в одной cache line
    b int64
}

// Хорошо — padding для изоляции
type Counters struct {
    a   int64
    _   [56]byte  // padding до 64 bytes (типичный размер cache line)
    b   int64
    _   [56]byte
}
```

#### sync.RWMutex vs sync.Mutex

```go
// RWMutex — когда читателей много больше писателей
type Cache struct {
    mu    sync.RWMutex
    items map[string]Item
}

func (c *Cache) Get(key string) (Item, bool) {
    c.mu.RLock()
    defer c.mu.RUnlock()
    item, ok := c.items[key]
    return item, ok
}

func (c *Cache) Set(key string, item Item) {
    c.mu.Lock()
    defer c.mu.Unlock()
    c.items[key] = item
}
```

---

### Алгоритмические оптимизации

#### Выбор структуры данных

```go
// map — O(1) lookup, но overhead на маленьких данных
// slice — O(n) lookup, но быстрее для n < ~10-20

// Для маленьких наборов slice может быть быстрее
func findInSlice(items []string, target string) bool {
    for _, item := range items {
        if item == target {
            return true
        }
    }
    return false
}
```

#### Lookup tables

```go
// Вместо вычисления — предвычисленная таблица
var sinTable [360]float64

func init() {
    for i := range 360 {
        sinTable[i] = math.Sin(float64(i) * math.Pi / 180)
    }
}

func fastSin(degrees int) float64 {
    return sinTable[degrees%360]
}
```

#### Кэширование результатов

```go
type ExpensiveCalculator struct {
    cache sync.Map
}

func (c *ExpensiveCalculator) Calculate(input string) int {
    if cached, ok := c.cache.Load(input); ok {
        return cached.(int)
    }

    result := expensiveOperation(input)
    c.cache.Store(input, result)
    return result
}
```

---

### Инструменты

#### golangci-lint с performance линтерами

```yaml
# .golangci.yml
linters:
  enable:
    - prealloc       # преаллокация слайсов
    - fieldalignment # выравнивание полей структур
    - gocritic       # включает performance hints
```

#### go tool trace

```bash
# Запись трейса
go test -trace=trace.out

# Просмотр
go tool trace trace.out
```

#### Полезные флаги компилятора

```bash
# Escape analysis
go build -gcflags="-m"

# Bounds check elimination
go build -gcflags="-d=ssa/check_bce/debug=1"

# Inlining decisions
go build -gcflags="-m=2"

# Все оптимизации
go build -gcflags="-m -m -d=ssa/check_bce/debug=1"
```

---

### Источники по производительности

- [go-perfbook](https://github.com/dgryski/go-perfbook) — исчерпывающее руководство
- [Go Optimization Guide](https://goperf.dev/) — интерактивные примеры
- [High Performance Go Workshop](https://dave.cheney.net/high-performance-go-workshop/dotgo-paris.html) — Dave Cheney
- [Bounds Check Elimination](https://go101.org/optimizations/5-bce.html) — Go 101

---

## Инициализация

### Struct Initialization

```go
// Правильно — с именами полей
user := User{
    Name: "John",
    Age:  30,
}

// Неправильно — без имён (хрупко при добавлении полей)
user := User{"John", 30}
```

### Избегай init()

```go
// Предпочитай явную инициализацию
func main() {
    db := setupDB()
    server := NewServer(db)
}

// Вместо
func init() {
    db = setupDB() // глобальное состояние
}
```

### Exit только в main()

```go
// Правильно
func main() {
    if err := run(); err != nil {
        slog.Error("fatal error", "error", err)
        os.Exit(1)
    }
}

func run() error {
    // вся логика здесь
    return nil
}

// Неправильно — os.Exit в библиотечном коде
func SomeLibraryFunc() {
    if err != nil {
        os.Exit(1)  // не делай так
    }
}
```

---

## Testing

### Table-driven tests

```go
func TestAdd(t *testing.T) {
    tests := []struct {
        name     string
        a, b     int
        expected int
    }{
        {"positive", 1, 2, 3},
        {"negative", -1, -2, -3},
        {"zero", 0, 0, 0},
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            got := Add(tt.a, tt.b)
            if got != tt.expected {
                t.Errorf("Add(%d, %d) = %d; want %d",
                    tt.a, tt.b, got, tt.expected)
            }
        })
    }
}
```

### Useful Test Failures

```go
// Правильно — понятное сообщение
if got != tt.want {
    t.Errorf("Foo(%q) = %d; want %d", tt.in, got, tt.want)
}

// Порядок: actual != expected, сообщение в том же порядке
```

### Избегай assert библиотек

```go
// Предпочитай явные проверки
if got != want {
    t.Errorf("...")
}

// Вместо
assert.Equal(t, want, got)  // скрывает контекст
```

### В тестах используй t.Fatal, не panic

```go
// Правильно
f, err := os.CreateTemp("", "test")
if err != nil {
    t.Fatal("failed to set up test")
}

// Неправильно
if err != nil {
    panic("failed to set up test")
}
```

---

## Документация

### Doc Comments

```go
// Package math provides basic constants and mathematical functions.
package math

// Request represents a request to run a command.
type Request struct { ... }

// Encode writes the JSON encoding of req to w.
func Encode(w io.Writer, req *Request) { ... }
```

- Комментарии — полные предложения
- Начинаются с имени того, что документируют
- Заканчиваются точкой
- Все экспортируемые имена должны иметь doc comments

---

## Логирование

Используй `slog` напрямую, настраивай в main:

```go
// В main.go
func main() {
    logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
        Level: slog.LevelInfo,
    }))
    slog.SetDefault(logger)

    // ...
}

// В остальном коде — используй slog напрямую
slog.Info("user created", "user_id", user.ID, "email", user.Email)
slog.Error("operation failed", "error", err)
```

---

## Don't Panic

```go
// panic только для действительно фатальных ситуаций
var _statusTemplate = template.Must(template.New("name").Parse(html))

// Для обычных ошибок — возвращай error
func Process() error {
    if invalid {
        return errors.New("invalid input")  // не panic
    }
}
```

---

## Crypto

```go
// Правильно — crypto/rand для генерации ключей
import "crypto/rand"

func Key() string {
    return rand.Text()
}

// Неправильно — math/rand для криптографии
import "math/rand"
// никогда для ключей!
```

---

## Разное

### Используй any вместо interface{}

```go
// Правильно
func Process(data any) error

// Устаревший стиль
func Process(data interface{}) error
```

### Используй for range N

```go
// Правильно (Go 1.22+)
for range 10 {
    doSomething()
}

for i := range 10 {
    fmt.Println(i)
}

// Устаревший стиль
for i := 0; i < 10; i++ {
    doSomething()
}
```

### Raw String Literals

```go
// Правильно
regexp.MustCompile(`\.hierarchie\.`)

// Неправильно — требует escaping
regexp.MustCompile("\\.hierarchie\\.")
```

### Reduce Nesting

```go
// Правильно — ранний continue/return
for _, v := range data {
    if v.F1 != 1 {
        slog.Info("invalid v", "value", v)
        continue
    }
    v = process(v)
    if err := v.Call(); err != nil {
        return err
    }
    v.Send()
}

// Неправильно — глубокая вложенность
for _, v := range data {
    if v.F1 == 1 {
        v = process(v)
        if err := v.Call(); err == nil {
            v.Send()
        } else {
            return err
        }
    } else {
        slog.Info("invalid v", "value", v)
    }
}
```

### Avoid shadowing builtins

```go
// Неправильно
var error string          // shadowing builtin
func foo(len int) { ... } // shadowing builtin

// Правильно
var errorMessage string
func foo(length int) { ... }
```

---

## Линтеры

Используй следующие линтеры:
- `errcheck` — проверка обработки ошибок
- `goimports` — форматирование и импорты
- `govet` — статический анализ
- `staticcheck` — расширенный статический анализ
- `revive` — современная замена golint

**Рекомендация:** используй `golangci-lint` как единый runner для всех линтеров.

---

## Источники

1. [Effective Go](https://go.dev/doc/effective_go)
2. [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments)
3. [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md)
4. [Google Go Style Guide](https://google.github.io/styleguide/go/decisions)
5. [Go Proverbs](https://go-proverbs.github.io/)
