# ADR-0007: Dev Cluster для локального тестирования

## Статус
Accepted

## Контекст

Для тестирования Desktop клиента нужна инфраструктура локального кластера:
- Запуск нескольких нод на одной машине
- Простая команда для разработчика (`make cluster-dev N=3`)
- Полноценный gossip между нодами
- TLS/mTLS как в production

Существующие компоненты готовы:
- `pkg/core/cluster/` — полная реализация memberlist
- `pkg/core/transport/` — QUIC транспорт
- `pkg/core/auth/` — challenge-response аутентификация
- `pkg/core/tlsconf/` — TLS конфигурация

Проблема: `cmd/quill-core/main.go` пуст, нет интеграции компонентов.

## Решение

### 1. TLS сертификаты для dev

**mkcert** с fallback на openssl self-signed:

```bash
# scripts/gen-dev-certs.sh
if command -v mkcert &> /dev/null; then
    mkcert -cert-file node-1.crt -key-file node-1.key node-1 localhost 127.0.0.1
else
    # openssl self-signed fallback
fi
```

Преимущества:
- mkcert создаёт CA доверенный системой — браузеры/клиенты не жалуются
- Работает с существующим `tlsconf.NodeProvider` без изменений
- NodeID извлекается из CN сертификата

Сертификаты хранятся в `.dev/certs/` (gitignored).

### 2. Структура cmd/quill-core

```
cmd/quill-core/
  main.go     # точка входа, flags, signal handling
  config.go   # структура Config, загрузка YAML
  server.go   # CoreServer с lifecycle
```

**Config** загружается из YAML с поддержкой env override:

```yaml
server:
  host: "0.0.0.0"
  port: 4433
cluster:
  node_name: "node-1"
  bind_addr: "0.0.0.0"
  bind_port: 7946
  seeds: []
tls:
  cert_file: ".dev/certs/node-1.crt"
  key_file: ".dev/certs/node-1.key"
  ca_file: ".dev/certs/cluster-ca.crt"
```

**CoreServer** интегрирует:
- `tlsconf.NodeProvider` — TLS и NodeID
- `cluster.MemberlistCluster` — gossip
- `auth.Authenticator` — challenge-response
- `routing.Router` — маршрутизация сообщений

### 3. Запуск кластера

```makefile
cluster-dev: build certs-dev
	./scripts/cluster-dev.sh $(N)
```

**scripts/cluster-dev.sh**:
1. Генерирует YAML конфиг для каждой ноды
2. Seeds = все ноды кроме первой
3. Запускает `./bin/quill-core -config .dev/node-N.yaml`
4. Логи в `.dev/logs/node-N.log`
5. PID файлы для управления
6. `trap SIGINT` для graceful shutdown всех нод

Вывод после запуска:
```
=== Cluster Info ===
Node       QUIC Address         Gossip Address
node-1     127.0.0.1:4433       127.0.0.1:7946
node-2     127.0.0.1:4434       127.0.0.1:7947
node-3     127.0.0.1:4435       127.0.0.1:7948

Logs: .dev/logs/node-*.log
Press Ctrl+C to stop cluster
```

### 4. Memberlist gossip encryption

Опционально для dev. Ключ генерируется скриптом:

```bash
head -c 32 /dev/urandom | xxd -p -c 32 > .dev/certs/gossip.key
```

## Альтернативы

### Insecure mode (отклонено)
Добавить флаг `--insecure` для отключения TLS.

Минусы:
- Код для production и dev расходится
- Скрывает проблемы с сертификатами до production
- Снижает security awareness разработчиков

### Docker Compose (отложено)
Каждая нода в контейнере, docker-compose.yml для оркестрации.

Минусы для MVP:
- Дополнительная зависимость (Docker)
- Сложнее отладка
- Больше time-to-first-test

Можно добавить позже как опцию.

### Автоматические свободные порты (отложено)
Нода сама находит свободный порт и сообщает его.

Минусы:
- Усложняет конфигурацию seeds
- Нужен service discovery
- Для dev достаточно фиксированных портов

## Последствия

### Положительные
- Разработчик запускает кластер одной командой
- TLS как в production — меньше сюрпризов при деплое
- Существующие компоненты используются без изменений
- Логи каждой ноды изолированы

### Отрицательные
- Нужен mkcert или openssl для генерации сертификатов
- Фиксированные порты — нельзя запустить два кластера одновременно
- Bash скрипты — хуже кросс-платформенность (Windows)

### Риски
- mkcert может быть недоступен — есть fallback на openssl
- Self-signed сертификаты могут вызвать проблемы в некоторых клиентах — документировать

## Ссылки
- [mkcert](https://github.com/FiloSottile/mkcert)
- ADR-0002: Core Architecture
- ADR-0003: Core Improvements
