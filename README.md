# trip-service

HTTP API для создания, получения и завершения поездок. Данные хранятся в PostgreSQL.
Контракт — `contracts/openapi/trip-service.openapi.yaml`.

## Запуск

```bash
cp environment.toml .   # если ещё нет в корне
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect

go mod download
make migrate
make run
```

`make migrate` запускает goose через `go tool` из модуля (`go.mod`), отдельно goose ставить не нужно.

Проверка:

```bash
curl -sS localhost:8080/health
curl -sS -X POST localhost:8080/api/v1/trips -H 'content-type: application/json' -d @trip.json
```

## Генерация кода

Нужен `mockgen` из модуля `go.uber.org/mock` (mockgen@v0.6.0):

```bash
go install go.uber.org/mock/mockgen@v0.6.0
```

Проверьте, что `$(go env GOPATH)/bin` есть в `PATH`, затем:

```bash
make generate
```

`make generate` собирает OpenAPI-сервер, protobuf-клиенты и серверы, а также моки. Для protobuf нужен `protoc`; плагины запускаются из `go.mod` через `go tool`.

## Makefile

| Цель | Что делает |
|---|---|
| `make run` | запуск сервиса |
| `make migrate` | накатить миграции |
| `make test` | unit-тесты с `-race` и покрытием |
| `make test-integration` | интеграционные тесты репозитория (нужен `DATABASE_URL`) |
| `make lint` | golangci-lint |
| `make generate` | OpenAPI + mocks |

## Docker

```bash
docker build -t trip-service:local .
docker run --rm -p 8080:8080 \
  --add-host=host.docker.internal:host-gateway \
  --env-file .env \
  trip-service:local
```

В `.env` для контейнера укажи Postgres через `host.docker.internal`, если БД слушает на хосте.

## Переменные окружения

См. `.env.example`. Значения подставляет `tripgoctl connect`; файл `.env` опционален, если переменные уже заданы в окружении.

| Переменная | Назначение |
|---|---|
| `HTTP_ADDR` | адрес HTTP-сервера |
| `GRPC_ADDR` | адрес gRPC-сервера |
| `LOG_LEVEL` | уровень логов |
| `SHUTDOWN_TIMEOUT` | бюджет graceful shutdown |
| `DATABASE_URL` | DSN PostgreSQL |
| `DATABASE_MAX_CONNS` | максимум соединений |
| `DATABASE_MIN_CONNS` | минимум соединений |
| `DATABASE_MAX_CONN_LIFETIME` | время жизни соединения |
| `DATABASE_CONNECT_TIMEOUT` | таймаут подключения |
| `DATABASE_QUERY_TIMEOUT` | таймаут операций с БД |
| `OTEL_SERVICE_NAME` | имя сервиса в телеметрии |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | адрес OTLP-коллектора |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | протокол OTLP |
| `OTEL_TRACES_SAMPLER` | сэмплер трейсов |
| `OTEL_RESOURCE_ATTRIBUTES` | доп. атрибуты ресурса |
| `POSITION_CHECK_INTERVAL` | период тикера сканера устаревших поездок |
| `POSITION_STALE_AFTER` | сколько без координат считать поездку устаревшей |
| `POSITION_WORKERS` | число воркеров пула |
| `POSITION_QUEUE_SIZE` | ёмкость очереди задач на пуш |
| `PUSH_GRPC_ADDR` | адрес gRPC Push Service |
| `PUSH_ADMIN_URL` | admin API заглушки (для ручных проверок) |
| `PUSH_REQUEST_TIMEOUT` | таймаут gRPC-вызова Push Service |
| `BROKER_BROKERS` | Kafka-брокеры через запятую |
| `TRIP_EVENTS_TOPIC` | топик событий поездок |
| `TRIP_COMMANDS_TOPIC` | топик команд поездок |
| `TRIP_COMMANDS_DLQ_TOPIC` | DLQ команд поездок |
| `CONSUMER_GROUP` | consumer group команд |

## gRPC API

Сервис слушает `GRPC_ADDR`, работает над теми же usecase, что и HTTP, и включает health service и reflection.

- `CreateTrip`
- `GetTrip`
- `FinishTrip`
- `AddPosition`
- `ListPositions`

| Доменная ошибка | gRPC-код |
|---|---|
| ошибка валидации | `INVALID_ARGUMENT` |
| `ErrTripNotFound` | `NOT_FOUND` |
| `ErrTripCompleted` | `FAILED_PRECONDITION` |
| `ErrDriverBusy` | `ALREADY_EXISTS` |
| прочие ошибки | `INTERNAL` |

## Kafka

`trip.events.v1` получает `TripCompletedEvent` в JSON. Ключ сообщения — `trip_id`. Заголовки: `event_type=trip.completed`, `event_id`, `content-type=application/json`. `event_id` одинаков в заголовке и теле.

`trip.commands.v1` принимает `CreateTripCommand` в JSON. Ключ — `driver_id`, consumer group — `trip-service`. Оффсет коммитится вручную после обработки. Создание поездки и запись `command_id` в `processed_commands` выполняются в одной транзакции. Повторный `command_id` коммитится как `duplicate` без второй поездки.

Необрабатываемая команда публикуется без изменения тела и ключа в `trip.commands.v1.dlq` с заголовками `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at`. После успешной записи в DLQ исходный оффсет коммитится, поэтому битое сообщение не блокирует партицию. Партиции обрабатываются независимо, порядок внутри каждой сохраняется.

Событие завершения публикуется после коммита транзакции поездки. При сбое процесса или Kafka между коммитом БД и успешным publish событие теряется; ошибка логируется и учитывается метрикой, но HTTP и gRPC по-прежнему возвращают успешное завершение. Это окно устраняется transactional outbox.

## Опрос устаревших поездок

Схема: **сканер (ticker) → ограниченная очередь → worker pool → Push Service**.

1. Фоновый сканер раз в `POSITION_CHECK_INTERVAL` выбирает из БД активные поездки, у которых `COALESCE(last_position_at, started_at)` старше `POSITION_STALE_AFTER`.
2. Каждую поездку пытается поставить в буферизованную очередь ёмкости `POSITION_QUEUE_SIZE` с дедупликацией «сейчас в очереди».
3. Фиксированное число воркеров (`POSITION_WORKERS`) забирает задачи и шлёт `REQUEST_POSITION` в Push Service (`driver_id` = получатель, в `data` — `trip_id`).
4. Приход координаты снимает поездку с учёта: задача из канала при обработке отбрасывается, пуш не уходит.

При исчерпании очереди новая задача **не блокирует сканер**: растут `tripgo.stale_checks{result=dropped}` и `tripgo.position_requests{result=dropped}`, в лог пишется `Warn`. Поездка не теряется — на следующем тике снова попадёт в выборку (отметку об отправке не храним, пауза между пушами = `POSITION_CHECK_INTERVAL`).

Остановка: HTTP и gRPC → consumer → сканер и доработка очереди воркерами → клиенты и пул БД, в бюджете `SHUTDOWN_TIMEOUT`.

## Архитектура

Слои:

```
cmd/service              → читает конфиг, зовёт container.New, ждёт сигнал
internal/container       → сборка зависимостей
internal/http            → транспорт: хендлеры, middleware, маппинг ошибок
internal/grpc            → gRPC-транспорт, interceptors, маппинг ошибок
internal/consumer        → Kafka consumer команд и DLQ
internal/messaging       → producer событий завершения
internal/usecase         → сценарии (create/get/finish/positions)
internal/domain/trip     → правила поездки и доменные ошибки
internal/repository      → PostgreSQL
internal/worker/positions → сканер + очередь + worker pool
internal/gateway/push    → gRPC-гейтвей в Push Service
internal/infra           → PostgreSQL, Kafka, транзакции, OpenTelemetry + slog
```

Зависимости направлены внутрь: HTTP и repository знают про usecase/domain, usecase знает про domain, domain никого не импортирует.

Интерфейсы объявлены в `contract.go` пакета-потребителя (usecase и http), а не рядом с реализацией. Так usecase описывает, что ему нужно, и его можно вызвать из другого транспорта без переписывания.

Отдельный пакет `model` не заводили: между слоями ходят типы из `domain/trip`. Это те же структуры данных, без дублирования.

### Ошибки

Доменные ошибки — в `internal/domain/trip`. Перевод в HTTP `Problem` — только в `internal/http/domainerror`. Хендлеры не разбирают `errors.Is` сами.

### Observability

Порядок middleware: Recover → Tracing → Logging → Metrics → роутер.

- логи: `slog` JSON в stdout, в записи есть `trace_id` и `span_id`
- трейсы: HTTP через otelhttp, БД через otelpgx
- метрики: `http.server.request.duration`, `http.server.active_requests`, `db.client.operation.duration`, `tripgo.trips.created`, `tripgo.trips.completed`

## Решения (из ЛР1, сохранены)

### Уровень изоляции транзакций

Read Committed. Запрет двух активных поездок держит partial unique index, завершение — `UPDATE ... WHERE status = 'active'`.

### Менеджер транзакций

`Do` открывает транзакцию и кладёт её в context. Репозиторий берёт executor из контекста. Создание поездки — один `Do` на `trips` + `trip_status_history`.

### Запрет двух активных поездок

Unique index `ON trips (driver_id) WHERE status = 'active'`. Конфликт → `23505` → `ErrDriverBusy` → `409`.

## Ответы на вопросы защиты

### 1. Где объявлены интерфейсы зависимостей и почему там; что изменится во 2-м транспорте (ЛР4)

Интерфейсы лежат в `contract.go` у **потребителя**, а не у реализации:

- usecase: `internal/usecase/trip/create/contract.go` — `tripRepository`, `txManager`, `logger`, `metrics`
- то же для `get` и `finish`
- HTTP: `internal/http/trip/*/contract.go` — интерфейс `usecase`, который хендлер вызывает
- middleware: `internal/http/middleware/contract.go` — неэкспортируемый `httpMetrics` для счётчика активных запросов

Почему так: usecase сам говорит, что ему нужно («сохрани поездку», «открой транзакцию»). Репозиторий только реализует эти методы. Реализаций может быть несколько, а usecase от них не зависит.

Когда в ЛР4 появится gRPC (второй транспорт):

- **не трогаем** domain и usecase — сценарии те же;
- **добавляем** пакет вроде `internal/grpc/...` с хендлерами, которые зовут те же usecase;
- **добавляем** маппинг доменных ошибок в gRPC-коды (рядом с HTTP `domainerror`);
- **меняем** `container`: создаём gRPC-сервер и передаём ему уже собранные usecase;
- HTTP остаётся как есть.

### 2. Тест и какая регрессия; почему unit, а не интеграционный

Пример: `TestExecute_DriverBusy` в `internal/usecase/trip/create/usecase_test.go`.

Что проверяет: при `Save` → `ErrDriverBusy` usecase возвращает эту ошибку наверх и **не** создаёт поездку (результат `nil`).

Какую регрессию ловит: если кто-то проглотит ошибку репозитория, подменит её или продолжит выполнение после `driver_busy`, тест упадёт. Без него можно случайно вернуть `500` вместо доменной ошибки или отдать «успешную» поездку при занятом водителе.

Почему unit: репозиторий и `TxManager` — моки (`gomock`), БД не нужна. Проверяем только логику usecase. Интеграционный тест был бы для SQL и уникального индекса в PostgreSQL (`repo_integration_test.go`).

### 3. Трейс в Jaeger, спаны и `trace_id` в логе

Как смотреть: `tripgoctl connect` → URL Jaeger → сервис `trip-service` → любой `POST /api/v1/trips`.

Что в трейсе обычно видно:

- корневой спан HTTP: `POST /api/v1/trips` (имя = method + шаблон маршрута);
- внутри — спаны БД от `otelpgx`: `pool.acquire`, `BEGIN`, `INSERT`, `COMMIT` (или `SELECT` на get/finish).

Как `trace_id` попадает в лог:

1. tracing middleware (`otelhttp`) создаёт корневой спан и кладёт его в `context` запроса;
2. дальше этот `context` идёт в хендлер → usecase → репозиторий;
3. наш `slog`-handler (`internal/infra/telemetry`) при каждой записи читает спан из `context` через `trace.SpanFromContext` и пишет поля `trace_id` и `span_id`.

Поэтому в логе `request handled` / `trip created` тот же `trace_id`, что у трейса в Jaeger — по нему их и связывают.
