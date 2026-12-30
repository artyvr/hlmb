# MusicBox (HLMB) — v1.1.0

[![CI](https://github.com/artyvr/hlmb/actions/workflows/ci.yml/badge.svg)](https://github.com/artyvr/hlmb/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/release/artyvr/hlmb)](https://github.com/artyvr/hlmb/releases) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

**Язык / Language:** [🇷🇺 Русская версия](#russian) · [🇬🇧 English version](#english)

> Этот файл содержит обе полные версии документации: сначала русскую, ниже — английскую.
> This README contains both full documentation languages: the Russian version first, followed by the English version below.

<a id="russian"></a>

## 🇷🇺 Русская версия (Russian)

Платформа потоковой музыки (self-hosted) для личного или семейного использования: Go API + метаданные в PostgreSQL 16, локальные аудиофайлы на диске (смонтированы только для чтения), полноценный веб-плеер на React со встроенной панелью администратора и клиент на Flutter для Android, Windows и Linux. Рассчитана на полностью автономную работу в домашней локальной сети (LAN) без внешних сервисов и CDN.

**Версия:** `1.1.0` (см. `VERSION`, `CHANGELOG.md`, `docs/release-checklist.md`).

### Возможности

- **Production-ready безопасность и эксплуатация:** харденинг контейнеров в Docker Compose (`no-new-privileges:true`, `pids_limit`, потолки памяти/CPU через `mem_limit`/`cpus`, `cap_drop: ALL` для backend, минимум capabilities для Nginx, непривилегированный UID `10001` у backend), конфигурируемый через env пул PostgreSQL (`pgx`), воспроизводимая сборка (`-buildvcs=false`), буферизация JSON и локальных загрузок в Nginx при прямом потоковом аудио, автоматический повтор подключения к БД до 60 с при одновременном рестарте после перезагрузки хоста.
- **Многопользовательская безопасность:** роли (`admin`/`user`), хеширование паролей Argon2id, JWT access-токены + ротируемые хешированные refresh-сессии с атомарным compare-and-swap, проверка живой отзывной сессии на каждом защищённом запросе, защита администратора от самоблокировки, создание первого администратора через переменные окружения, блокировка после неудачных входов + лимит частоты auth-запросов по IP, доверие заголовкам прокси только из разрешённых CIDR.
- **Медиатека:** корневые папки (проверка реальных путей, защита от симлинков), чтение метаданных из тегов и через `ffprobe`, извлечение встроенных обложек и кэш по хешу контента, пакетные upsert-процессы пулом воркеров, периодическое и ручное сканирование, безопасная сверка отсутствующих/удалённых файлов (пропускается при неполном обходе или отмене), ручные переопределения метаданных, которые переживают пересканирование и корректно возвращаются к тегам при сбросе.
- **Каталог и контент:** курсорная пагинация треков/альбомов/исполнителей (`sort` + `order`, метаданные ReplayGain), полнотекстовый поиск + префиксный + триграммный (GIN `BitmapOr` и откат при опечатках, экранирование подстановочных знаков), плейлисты (CRUD, порядок треков, импорт/экспорт M3U/M3U8, токен доступа по ссылке, изоляция владельца), избранное (треки/альбомы/исполнители), история прослушиваний и топ-статистика, синхронизированный LRC-текст песен.
- **Потоковое воспроизведение:** поддержка `Range`/`206` и `HEAD` как для оригинальных файлов, так и для кэшированных перекодирований; `quality=original|high|medium|low|lossless` или `transcode=mp3|aac|opus|flac&br=...`; Bearer ИЛИ короткоживущие привязанные к сессии HMAC-токены потоков (отозванные сессии/пользователи сразу отклоняются); ограниченная параллельность FFmpeg с дедупликацией single-flight, отмена по контексту и LRU-очистка кэша по размеру и возрасту, лимит одновременных потоков.
- **Реальное время и синхронизация настроек:** WebSocket-хаб с регистрацией до завершения handshake (первые события не теряются), адресные события для пользователя (`favorites.updated`, `playlist.updated`, `user.settings.updated`), строгая проверка Origin, heartbeat, защита от медленных потребителей и повторные проверки сессий; настройки плеера, эквалайзера и темы Catppuccin сохраняются в JSONB аккаунта и синхронизируются между клиентами.
- **Веб-плеер и админка:** полностью русский интерфейс (`<html lang="ru">`, русские подписи, `aria-label`, локализованные ошибки API и склонения «1 трек / 2 трека / 5 треков», даты и числа `ru-RU`), палитры **Catppuccin** (Mocha по умолчанию, Macchiato, Frappé и Latte — с превью палитры в профиле и миграцией старых `dark`/`light`), современные локальные SVG-иконки и SVG-логотип/favicon без внешних CDN, защита карточек и таблиц от выхода длинных названий за рамки (многоточие + `table-layout: fixed`). Главная, Поиск, Медиатека (треки/альбомы/исполнители/жанры), страницы альбомов и исполнителей, категоризированный поиск, плейлисты, избранное, история, очередь/перемешивание/повтор, полноэкранный плеер, 10-полосный эквалайзер Web Audio с пресетами, кроссфейд (две звуковые деки, 0–12 с), ReplayGain (`off`/`track`/`album`), синхронный LRC-текст с перемоткой по нажатию, клавиши MediaSession, адаптивная мобильная вёрстка. Панель управления: статистика сервера, управление пользователями и отзыв сессий, корни библиотеки и сканирования (включая ошибки по каждому запуску и переопределение метаданных), просмотр кольцевого буфера журналов, только чтение не-секретных настроек запуска.
- **Клиент Flutter (Windows / Linux / Android):** русский интерфейс и русские ошибки API на всех экранах (склонения «1 трек / 2 трека / 5 треков», даты `ru-RU`, системные локализации Material `ru_RU`), 4 темы Catppuccin (`mocha`, `macchiato`, `frappe`, `latte`) с синхронизацией через `settings.theme` с веб-версией, современные Material-иконки и векторный логотип MusicBox, новые иконки приложения (Android adaptive + PNG, мультиразмерный `.ico` для Windows, bundle/hicolor для Linux), защита карточек и списков от переполнения, модальное окно «Добавить в плейлист», живой поиск с debounce и редактор LRC-текста. Riverpod + защищённое хранилище токенов (с fallback в память, если системное хранилище ключей недоступно), auth/refresh/профиль/сессии, реальные аудиодвижки: `just_audio` + `audio_service` на Android (фоновое воспроизведение, уведомление/экран блокировки, аппаратный 10-полосный EQ Android, подключённый к реальной аудиосессии) и `media_kit` (libmpv) на Windows/Linux (с MPRIS на Linux и исправлением порядка `libgcc_s` в линковке Linux для стабильности `libmpv` и LuaJIT), LRC-текст с перемоткой по нажатию, интерфейс с честным учётом возможностей платформы, синхронизация настроек между устройствами и живые обновления по WebSocket.

- **Скачивание клиентов из веб-интерфейса:** страница **«Скачать клиенты»** (`/downloads`, пункт в боковом меню для всех пользователей) даёт кнопки скачивания приложений Android, Windows и Linux **с GitHub** и **локально** (прямо с сервера MusicBox из папки `downloads/` через `/api/v1/client-downloads/files/<имя файла>` или по любой ссылке в локальной сети). Администратор редактирует все ссылки, подписи версий, подсказки, источник по умолчанию и ссылку на страницу релизов GitHub во вкладке **«Клиенты и ссылки»** админ-панели (`/admin/downloads`); настройки хранятся в PostgreSQL.

### Готовые клиенты и серверные образы (GitHub Release + Docker Hub)

Готовые пакеты клиентов и серверные образы собираются через GitHub Actions (`.github/workflows/`):

- **`Release Clients`** (`release-clients.yml`) — собирает Android release APK (универсальный + по ABI) и `.aab` (подписываются с проверкой `apksigner`, если заданы секреты `ANDROID_KEYSTORE_*`; иначе остаются неподписанными с предупреждением — это ожидаемое поведение), портативный `.zip` для Windows x64 и пакеты Linux `.tar.gz` + `.deb`. При пуше тега `v*` (или ручном запуске с `create_release=true`) публикуется **GitHub Release** с `SHA256SUMS.txt`, заметками из `CHANGELOG.md` и вложенным `docker-compose.hub.yml`. Ручной `workflow_dispatch` с `create_release=false` собирает тестовые артефакты без публикации релиза.
- **`Docker Hub Images`** (`docker-hub.yml`) — собирает мультиархитектурные (`linux/amd64`, `linux/arm64`) серверные образы и публикует их в **один репозиторий Docker Hub** `<DOCKERHUB_USERNAME>/musicbox` с тегами `backend-<version>` / `web-<version>` (а также `backend-<major.minor>` / `web-<major.minor>`, и `backend-latest` / `web-latest` для стабильных тегов или при `push_latest=true`). Запускается по тегам `v*` или вручную через `workflow_dispatch` (нужны GitHub Secrets `DOCKERHUB_USERNAME` и access token `DOCKERHUB_TOKEN`; опциональная переменная `DOCKERHUB_NAMESPACE` переопределяет namespace, по умолчанию берётся `DOCKERHUB_USERNAME`).
- **Запуск сервера из готовых образов Docker Hub (без сборки и без клонирования репозитория)** с помощью `docker-compose.hub.yml` и `.env`, созданного `scripts/init-hub-env.py` (права `0600`, случайные секреты, проверенная валидность compose):
  ```bash
  python3 scripts/init-hub-env.py --dockerhub-user <ваш-namespace-на-docker-hub> --version 1.1.0 --music-path /srv/music --port 80
  docker compose -f docker-compose.hub.yml up -d
  ```
  Для запуска из скачанного отдельно файла `docker-compose.hub.yml` (без клонирования репозитория) используйте самодостаточный блок генерации `.env` на `python3` в начале `docker-compose.hub.yml` или в заметках GitHub Release.

Подробная пошаговая инструкция по публикации на GitHub, секретам, тегам, workflows и развёртыванию из Docker Hub: **`docs/github-release-and-hub.md`**. Политика безопасности и руководство по участию: `SECURITY.md` и `CONTRIBUTING.md`.

### Быстрый старт на Linux-сервере (Docker Compose)

Понадобятся только **Docker Engine + Docker Compose v2** (или Podman с совместимым compose) и `openssl` — backend и web собираются в многоступенчатых Dockerfile (`web/dist` собирается внутри образа; Node/Go на хосте НЕ требуются).

```bash
# 1. Создать .env со случайными сильными секретами и начальным паролем администратора
#    (права 0600) и указать MUSICBOX_MUSIC_PATH на папку с музыкой на хосте.
./scripts/init-env.sh --music-path /srv/music --port 80 --admin-user admin

# 2. Запустить стек (сборка backend и frontend+nginx, загрузка postgres:16-alpine).
docker compose up -d --build

# 3. Проверить здоровье сервисов и выполнить smoke-тест.
curl -fsS http://127.0.0.1/healthz
curl -fsS http://127.0.0.1/readyz
./scripts/smoke-stack.sh --require-library   # после добавления корня /music и сканирования в «Панель управления -> Библиотека»

# 4. Прочитать начальный пароль администратора из защищённого .env:
grep '^MUSICBOX_ADMIN_' .env
```

После первого входа на `http://<server>/`:

1. Откройте **Панель управления → Библиотека**, добавьте путь `/music` (путь монтирования внутри контейнера; для подпапки используйте `/music/Subdir`) и нажмите **Сканировать все**. Музыка смонтирована **только для чтения** (`/music:ro`).
2. Создайте аккаунты для семьи в **Панель управления → Пользователи** (или временно включите `MUSICBOX_ALLOW_REGISTRATION=true`).
3. Смените начальный пароль администратора в **Профиль и настройки → Смена пароля** (это завершит все сессии, поэтому войдите заново), затем удалите `MUSICBOX_ADMIN_PASSWORD` из `.env` (или оставьте `MUSICBOX_ADMIN_USERNAME`/`MUSICBOX_ADMIN_PASSWORD` пустыми при перезапусках — начальная настройка никогда не перезаписывает уже существующие пароли).

Заметки по rootless Podman и полный справочник переменных окружения/TLS: `docs/deployment/README.md`. Для rootless Podman устанавливайте `MUSICBOX_WEB_PORT` в непривилегированный порт (например, `8080`/`18089`); если подключаетесь к Docker-совместимому сокету Podman через Docker Compose, см. проверенные команды в документе по развёртыванию.

### Резервное копирование, восстановление, обновление и smoke-проверка

```bash
./scripts/backup.sh                         # атомарный проверенный .sql.gz (0600) + .sha256 + .meta + ротация старых копий
./scripts/restore.sh backups/<file>.sql.gz  # с интерактивным подтверждением; --yes для неинтерактивного запуска
# Двухфазное восстановление: проверяет gzip + SHA-256, загружает дамп во временную staging-БД в одной транзакции,
# переключает БД только после успешной загрузки, перезапускает backend (применяющий миграции), проверяет готовность
# и автоматически откатывается при неудачной проверке готовности. Аудиофайлы и восстановимый кэш не входят в дампы БД.

./scripts/verify-openapi.py                 # или python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security
# Глубокая сквозная проверка стека с реальным браузером против запущенного стека (8 групп проверок):
BASE_URL=http://127.0.0.1:8080 ADMIN_USER=admin ADMIN_PASSWORD='...' WEB_CONTAINER=musicbox-web-1 \
  node scripts/cross-stack-verify.cjs       # или: make cross-stack BASE_URL=... ADMIN_PASSWORD=...
make help                                   # основные цели для разработки и эксплуатации
```

Подробные руководства: `docs/deployment/README.md`, `docs/deployment/backup-restore.md`, `docs/deployment/upgrade.md`.

### Локальная разработка и тесты

```bash
# Backend (Go 1.24+; в go.mod указано go 1.24.0; проверено на Go 1.27.5)
cd backend
go vet ./...
go test ./...            # unit-тесты работают без БД; интеграционные тесты БД пропускаются, если URL не задан
MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5432/musicbox_test?sslmode=disable' \
  go test -race -count=1 -timeout=5m ./...   # НИКОГДА не указывайте неодноразовую БД: тесты выполняют TRUNCATE таблиц

# Web (Node 22 + npm; `npm ci` использует закоммиченный package-lock.json)
cd web
npm ci
npm run typecheck
npm run test             # unit/компонентные тесты Vitest (114 тестов)
npm run build            # записывает сборку в web/dist
npm run test:e2e         # браузерный E2E на Playwright (генерирует MP3-фикстуры через ffmpeg; см. web/README.md)

# Flutter (Flutter 3.50 / Dart 3.14; в Flutter 3.50 SDK используется пакет `material_ui`)
cd clients/flutter
flutter pub get
flutter analyze
flutter test             # unit/widget-тесты (87 тестов; 2 аппаратных/scale-теста пропускаются по умолчанию)
```

Профилирование масштаба (опционально, запускается только на выделенной scale-БД): `MUSICBOX_SCALE_TEST=1 MUSICBOX_SCALE_SCAN_TEST=1 MUSICBOX_TEST_DATABASE_URL=... go test -v -run TestScalePerf100k ./tests` и `go test -run '^$' -bench BenchmarkScale -benchmem ./tests`. Измеренные значения приведены в `docs/performance.md`.

CI (`.github/workflows/ci.yml`) выполняет race-тесты backend (через `scripts/go-test-ci.py`, который выводит `::error`-аннотации GitHub с именами и текстами упавших тестов) и сверку OpenAPI на PostgreSQL 16, typecheck/тесты/сборку web, analyze/тесты Flutter, сборку Android APK, Linux, нативную сборку Windows и сквозную джобу сборки Compose с наполнением фикстурами, smoke-тестом, бэкапом и проверкой восстановления на Docker Engine. Все используемые внешние GitHub Actions работают на рантайме Node.js 24. Dependabot настроен на группировку минорных/патч-обновлений по экосистемам; автоматические мажорные PR отключены (security-обновления при этом продолжают приходить автоматически).

### Статус проверки по платформам (честные границы проверенного)

| Цель клиента | Код / конфигурация | Проверено на этом Linux-хосте | Настроено в CI на нативных раннерах |
|---|---|---|---|
| Web (Chrome/Firefox, десктоп и мобильные окна) | Готово | Unit-тесты (114 Vitest), 16-шаговый браузерный E2E (русские селекторы UI, проверки тем Catppuccin и отсутствия переполнения, самонаполняющиеся фикстуры), `scripts/cross-stack-verify.cjs` (8 групп) против контейнерного стека Nginx | Сборка и unit в CI; smoke стека в CI |
| Android | Готово | Release APK по ABI собраны; живой API smoke; проверки UI и воспроизведения на KVM-эмуляторе Android 14 (поток идёт, аппаратный EQ подключён к аудиосессии); `integration_test/smoke_test.dart` пройден против реального сервера | `flutter build apk --release --split-per-abi` |
| Linux desktop | Готово | Release-бандлы и `.deb` собраны через libmpv (`media_kit`) и clang/GCC; реальный стриминг на живом бинарнике Linux проверен (`0:04` → `0:11`) и 380-секундное воспроизведение без падений (благодаря линковке с системным `libgcc_s` перед движком Flutter для LuaJIT); widget smoke-тесты в Flutter harness | `flutter build linux --release` |
| Windows | Конфигурация готова (`media_kit` + `media_kit_libs_windows_audio`, раннеры, CMake, мультиразмерный `.ico`) | На Linux не кросс-компилируется (Flutter требует Windows + Visual Studio); общий Dart-код и Windows-сценарии проверены тестами и анализатором; управление SMTC с экрана блокировки не подключено (`lockScreenControls=false` честно указано в UI; звук идёт через `media_kit`) | `windows-latest`: `flutter build windows --release` + упаковка zip в `release-clients.yml` |

Публикация релизного тега `v1.1.0` и обязательные проверки перед ним описаны в `docs/release-checklist.md` (точные команды тегов приведены там). Нативная сборка Windows выполняется в CI на раннере `windows-latest`. Клиенты выпускаются только для **Android, Linux и Windows** — поддержка iOS и macOS удалена из клиентов, сборок и CI.

### Структура проекта

```
backend/           Go API, встроенные миграции (000001..000005), сервисы и integration/load/scale-тесты
web/               Веб-плеер и админ-панель на React 18 + TypeScript + Vite, тесты Vitest, скрипт Playwright E2E
clients/flutter/   Клиент Flutter (Android/Windows/Linux), Riverpod, just_audio, media_kit, тесты и UI smoke
deploy/docker/     Многоступенчатые Dockerfile для backend (Go+FFmpeg, мультиархитектура) и web (сборка Node -> Nginx)
docker-compose.hub.yml  Запуск готовых образов Docker Hub (один репозиторий <DOCKERHUB_USERNAME>/musicbox, теги backend-/web-)
.env.hub.example   Шаблон переменных окружения для docker-compose.hub.yml (см. scripts/init-hub-env.py)
deploy/nginx/      Защищённый конфиг Nginx (CSP и security-заголовки, прокси WS, без логирования query-токенов, пример TLS)
deploy/systemd/    Примеры systemd-сервиса и таймера бэкапов
docs/              Развёртывание, бэкап/восстановление, обновление, API + OpenAPI, руководства пользователя/админа, архитектура, производительность
scripts/           init-env, backup, атомарный restore, smoke-stack, go-test-ci.py, cross-stack-verify.cjs, проверка паритета маршрутов OpenAPI
docker-compose.yml Самодостаточный production-стек (postgres + backend + web/nginx, именованные тома, ротация логов)
```

### Индекс документации

- `PROJECT_PLAN.md` — цели, архитектурные решения, статус фаз поставки, критерии готовности
- `ARCHITECTURE.md` — устройство системы, модули, схема БД, безопасность, аудиодвижки, развёртывание
- `TASKS.md` — чек-лист задач по фазам с заметками верификации и журналом решений
- `CHANGELOG.md`, `VERSION`, `docs/release-checklist.md` — журнал изменений, версия, гейты релиза и шаги тегирования
- `docs/github-release-and-hub.md` — публикация на GitHub, секреты, workflows клиентских релизов и Docker Hub, использование Hub compose
- `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md` — лицензия MIT, политика приватного сообщения об уязвимостях, руководство для контрибьюторов
- `docs/api/README.md`, `docs/api/openapi.yaml` — руководство по API и спецификация OpenAPI 3.1
- `docs/user-guide.md` — руководство пользователя (веб и приложения Flutter)
- `docs/admin-guide.md` — руководство администратора сервера (админ-панель, корни, пользователи, сканирования, журналы, ссылки скачивания клиентов)
- `docs/deployment/` — справочник по установке/TLS/настройкам, бэкапу и восстановлению, обновлению и откату
- `docs/development/README.md` — окружение разработки, тестирование, бенчмарки масштаба, соглашения
- `docs/architecture/README.md` — архитектурные заметки по пакетам
- `docs/performance.md` — измеренные результаты нагрузочных/масштабных/потоковых и скан-тестов
- `docs/backend-optimization.md` — аудит архитектуры и циклов Go backend, профилирование `pprof`/`benchstat` и измеренные результаты оптимизаций
- `docs/postgres-optimization.md` — аудит и измеренная оптимизация PostgreSQL: индексы, покрытие FK, EXPLAIN ANALYZE, janitor `ctid`-батчи, рост БД, FTS/`pg_trgm`
- `clients/flutter/README.md`, `web/README.md` — руководства по сборке, возможностям и тестам конкретных клиентов

### Лицензия

Распространяется под лицензией **MIT** — см. `LICENSE`. Аудиофайлы остаются в вашей файловой системе и никогда не загружаются третьим лицам. Для работы во время выполнения не требуются внешние музыкальные сервисы, CDN или веб-шрифты. Сторонние зависимости сохраняют свои собственные лицензии.

---

<a id="english"></a>

## 🇬🇧 English version

Self-hosted music streaming platform for personal/family use: Go API + PostgreSQL 16 metadata, local audio files on disk (mounted read-only), a full React web player with built-in admin panel, and a Flutter client for Android, Windows and Linux. Designed to run fully offline on a home LAN.

**Version:** `1.1.0` (see `VERSION`, `CHANGELOG.md`, `docs/release-checklist.md`).

## Features

- **Production security & operations:** Docker Compose hardening (`no-new-privileges:true`, `pids_limit`, memory/CPU ceilings via `mem_limit`/`cpus`, `cap_drop: ALL` on backend, minimal capabilities on Nginx, non-root UID `10001` backend), env-configurable PostgreSQL `pgx` connection pool, reproducible builds (`-buildvcs=false`), buffered Nginx responses for JSON and local package downloads while keeping streams/WebSockets unbuffered, and up to 60s automatic DB connect retries on simultaneous post-reboot container startup.
- **Multi-user security:** roles (`admin`/`user`), Argon2id password hashing, JWT access tokens + rotating hashed refresh sessions with atomic compare-and-swap, live session revocation checks on every protected request, admin self-lockout protection, first-admin bootstrap via env, login failure lockout + per-IP auth rate limiting, proxy-IP trust only from configured CIDRs.
- **Music library:** directory roots (validated real paths, symlink-safe), metadata via tags + `ffprobe`, embedded cover extraction & content-hash cache, batch upserts by worker pool, periodic & manual scans, safe missing/deleted reconciliation (skipped on incomplete walks/cancellation), manual metadata overrides that survive rescans and restore cleanly from tags on reset.
- **Catalog & content:** cursor-paginated tracks/albums/artists (`sort` + `order`, ReplayGain metadata), FTS + prefix + trigram search (GIN `BitmapOr` and typo fallback, wildcard-escaped), playlists (CRUD, ordering, M3U/M3U8 import/export, share token, owner isolation), favorites (track/album/artist), listening history & top stats, LRC-synced lyrics.
- **Streaming:** `Range`/`206` and `HEAD` support on original files and cached transcodes, `quality=original|high|medium|low|lossless` or `transcode=mp3|aac|opus|flac&br=...`, Bearer OR short-lived session-bound HMAC stream tokens (revoked sessions/users immediately rejected), bounded FFmpeg concurrency with single-flight deduplication, context cancellation and size/age LRU cache eviction, stream concurrency caps.
- **Realtime & settings sync:** WebSocket hub with pre-handshake registration (no lost first events), per-user targeted events (`favorites.updated`, `playlist.updated`, `user.settings.updated`), strict Origin checks, heartbeat, slow-consumer protection and session re-checks; user player/EQ/theme settings persisted to account JSONB and synced across clients.
- **Web player + admin UI:** full Russian UI (`<html lang="ru">`, Russian labels, `aria-label`, localized API error messages and pluralization, `ru-RU` dates and numbers), **Catppuccin** palettes (Mocha by default, Macchiato, Frappé and Latte, with palette preview in Profile and migration from legacy `dark`/`light`), modern local SVG icons and SVG logo/favicon with no external CDNs, card/table overflow protection for long titles (ellipsis + `table-layout: fixed`). Home, Library (tracks/albums/artists/genres), detail pages, categorized search, playlists, favorites, history, queue/shuffle/repeat, fullscreen player, 10-band Web Audio EQ with presets, crossfade (two audio decks, 0–12s), ReplayGain (`off`/`track`/`album`), LRC sync & tap-to-seek, MediaSession keys, responsive mobile layout. Admin panel: dashboard stats, user management & session revocation, library roots & scans & per-run error details & metadata overrides, live log ring buffer view, read-only non-secret runtime settings.
- **Flutter client (Windows / Linux / Android):** Russian UI and localized Russian API errors on every screen (Russian pluralization, `ru-RU` dates, Material `ru_RU` localizations), 4 Catppuccin themes (`mocha`, `macchiato`, `frappe`, `latte`) synchronized via `settings.theme` with the web client, modern Material icons and vector MusicBox logo, new app icons (Android adaptive + PNG, Windows multi-size `.ico`, Linux bundle/hicolor), card/list overflow protection, modal Add-to-Playlist, debounced live search and LRC lyrics editor. Riverpod + secure token storage (in-memory fallback when keyring unavailable), auth/refresh/profile/sessions, real audio backends: `just_audio` + `audio_service` on Android (background, notification/lockscreen, native Android 10-band audio-effect EQ attached to real session) and `media_kit` (libmpv) on Windows/Linux (with Linux MPRIS media controls and Linux `libgcc_s` unwinder-order fix for libmpv LuaJIT stability), LRC lyrics with tap-to-seek, capability-aware UI, cross-device settings sync, WS live updates.

- **Client downloads in Web UI:** the **Downloads page** (`/downloads`, sidebar entry for every user) provides download buttons for Android, Windows and Linux clients from **GitHub** and **locally** (served directly by the MusicBox server from the `downloads/` folder via `/api/v1/client-downloads/files/<filename>`, or any custom LAN URL). Administrators edit all links, version labels, hints, default source and the GitHub Releases URL in **Admin → «Клиенты и ссылки»** (`/admin/downloads`); settings are stored in PostgreSQL.

## Prebuilt clients & prebuilt server images (GitHub Release + Docker Hub)

Prebuilt client packages and prebuilt server images are built by GitHub Actions (`.github/workflows/`):

- **`Release Clients`** (`release-clients.yml`) — builds Android release APKs (universal + per-ABI) and `.aab` (signed with `apksigner` verification when `ANDROID_KEYSTORE_*` secrets are set; unsigned with warnings otherwise), Windows x64 `.zip` bundle and Linux `.tar.gz` + `.deb` packages. On pushing a tag `v*` it publishes a **GitHub Release** with `SHA256SUMS.txt`, release notes from `CHANGELOG.md` and `docker-compose.hub.yml` attached. Manual `workflow_dispatch` runs build test artifacts without releasing unless `create_release=true`.
- **`Docker Hub Images`** (`docker-hub.yml`) — builds multi-arch (`linux/amd64`, `linux/arm64`) server images and publishes them to **one Docker Hub repository** `<DOCKERHUB_USERNAME>/musicbox` with tags `backend-<version>` / `web-<version>` (plus `backend-latest` / `web-latest` for stable tags). Runs on tags `v*` or manual `workflow_dispatch` (requires GitHub secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` access token).
- **Run server from prebuilt Docker Hub images (no build, no source checkout needed)** using `docker-compose.hub.yml` and `.env` created by `scripts/init-hub-env.py` (mode `0600`, random secrets, compose-validated):
  ```bash
  python3 scripts/init-hub-env.py --dockerhub-user <your-dockerhub-namespace> --version 1.1.0 --music-path /srv/music --port 80
  docker compose -f docker-compose.hub.yml up -d
  ```
  To run from `docker-compose.hub.yml` downloaded standalone (without repo checkout), use the self-contained `python3` `.env` generator block documented at the top of `docker-compose.hub.yml` or in GitHub Release notes.

Full step-by-step guide to GitHub publication, secrets, tags, workflows and Docker Hub deployment: **`docs/github-release-and-hub.md`**. Security policy and contribution guide: `SECURITY.md` and `CONTRIBUTING.md`.

## Quick start on a Linux server (Docker Compose)

Only **Docker Engine + Docker Compose v2** (or Podman with Docker-compatible compose) and `openssl` are needed — backend and web build in multi-stage Dockerfiles (`web/dist` is built inside the image; host Node/Go are NOT required).

```bash
# 1. Generate .env with random strong secrets, initial admin credentials (mode 0600)
#    and point MUSICBOX_MUSIC_PATH to your music directory on the host.
./scripts/init-env.sh --music-path /srv/music --port 80 --admin-user admin

# 2. Start stack (builds backend, frontend+nginx, pulls postgres:16-alpine).
docker compose up -d --build

# 3. Check health and smoke test.
curl -fsS http://127.0.0.1/healthz
curl -fsS http://127.0.0.1/readyz
./scripts/smoke-stack.sh --require-library   # after adding /music root & scanning in Admin -> Library

# 4. Read initial admin password from protected .env:
grep '^MUSICBOX_ADMIN_' .env
```

After first sign-in at `http://<server>/`:

1. Go to **Admin panel -> Library**, add root path `/music` (container mount path; use `/music/Subdir` for a subfolder), click **Scan all**. Music is mounted **read-only** (`/music:ro`).
2. Create family accounts in **Admin panel -> Users** (or temporarily enable `MUSICBOX_ALLOW_REGISTRATION=true`).
3. Change the bootstrap admin password in **Profile & settings -> Change password** (this revokes all sessions, so sign in again), then remove `MUSICBOX_ADMIN_PASSWORD` from `.env` (or leave `MUSICBOX_ADMIN_USERNAME`/`MUSICBOX_ADMIN_PASSWORD` empty on restarts — bootstrap never overwrites existing passwords).

Rootless Podman notes and full env/TLS reference: `docs/deployment/README.md`. For rootless Podman set `MUSICBOX_WEB_PORT` to an unprivileged port (e.g. `8080`/`18089`); if you connect to Podman's Docker-compatible socket with Docker Compose, see the verified commands in the deployment doc.

## Backup, restore, upgrade & smoke verification

```bash
./scripts/backup.sh                         # atomic verified .sql.gz (0600) + .sha256 + .meta + retention
./scripts/restore.sh backups/<file>.sql.gz   # interactive confirm; --yes for non-interactive
# Two-phase restore: verifies gzip + SHA-256, loads into a staging DB inside a single transaction,
# swaps DBs only after load succeeds, restarts backend (which applies migrations), checks readiness
# and rolls back automatically if readiness fails. Music files and regenerable cache are not in DB dumps.

./scripts/verify-openapi.py                 # or python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security
# Deep cross-stack + real-browser verification against a running stack (8 groups):
BASE_URL=http://127.0.0.1:8080 ADMIN_USER=admin ADMIN_PASSWORD='...' WEB_CONTAINER=musicbox-web-1 \
  node scripts/cross-stack-verify.cjs       # or: make cross-stack BASE_URL=... ADMIN_PASSWORD=...
make help                                   # common dev & ops targets
```

Detailed guides: `docs/deployment/README.md`, `docs/deployment/backup-restore.md`, `docs/deployment/upgrade.md`.

## Local development & tests

```bash
# Backend (Go 1.24+; module go 1.24.0; verified with Go 1.27.5)
cd backend
go vet ./...
go test ./...            # unit tests run without DB; DB integration tests skip unless URL set
MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5432/musicbox_test?sslmode=disable' \
  go test -race -count=1 ./...   # NEVER point this at a non-disposable DB: tests TRUNCATE tables

# Web (Node 22 + npm; `npm ci` uses committed package-lock.json)
cd web
npm ci
npm run typecheck
npm run test             # Vitest unit/component tests
npm run build            # writes web/dist
npm run test:e2e         # Playwright browser E2E (self-seeds ffmpeg fixtures; see web/README.md)

# Flutter (Flutter 3.50 / Dart 3.14; `material_ui` package used by Flutter 3.50 SDK)
cd clients/flutter
flutter pub get
flutter analyze
flutter test
```

Scale profiling (opt-in, runs on a dedicated scale DB only): `MUSICBOX_SCALE_TEST=1 MUSICBOX_SCALE_SCAN_TEST=1 MUSICBOX_TEST_DATABASE_URL=... go test -v -run TestScalePerf100k ./tests` and `go test -run '^$' -bench BenchmarkScale -benchmem ./tests`. Measured numbers are in `docs/performance.md`.

CI (`.github/workflows/ci.yml`) runs backend race tests (wrapped by `scripts/go-test-ci.py` so failing tests emit GitHub `::error` annotations) + OpenAPI parity on PostgreSQL 16, web typecheck/tests/build, Flutter analyze/tests, Android APK, Linux and native Windows release builds, and an end-to-end Compose build/seed/smoke/backup/restore job on Docker Engine.

## Platform verification status (honest scope)

| Client target | Code / config | Verified on this Linux host | Native-runner CI configured |
|---|---|---|---|
| Web (Chrome/Firefox desktop & mobile viewports) | Done | Unit tests (114 Vitest), 16-step browser E2E (all passing) (Russian UI selectors, Catppuccin theme & overflow checks, portable self-seeding fixtures), `scripts/cross-stack-verify.cjs` (8 groups) against Nginx container stack | Build & unit in CI; stack smoke in CI |
| Android | Done | Release APKs built; live API smoke; KVM Android 14 emulator UI & playback checks (ExoPlayer playback advancing, native EQ DSP attached); `integration_test/smoke_test.dart` passed against live server | `flutter build apk --release --split-per-abi` |
| Linux desktop | Done | Release bundles & `.deb` built via libmpv (`media_kit`) and clang/GCC; real libmpv streaming playback on live Linux binary verified (`0:04` -> `0:11`) and 380s stress playback without crashes (with `libgcc_s` unwinder-order fix); widget smoke tests in Flutter harness | `flutter build linux --release` |
| Windows | Config done (`media_kit` + `media_kit_libs_windows_audio`, runners, CMake) | Cannot cross-compile on Linux (Flutter requires Windows + Visual Studio); Windows SMTC lockscreen controls not wired (`lockScreenControls=false` reported honestly; audio plays via media_kit) | `windows-latest`: `flutter build windows --release` |

Release tag creation and gates for `v1.1.0` are documented in `docs/release-checklist.md` (exact tag commands live there). Native Windows builds run in CI on `windows-latest` runners. Clients are built only for **Android, Linux and Windows** — iOS and macOS support has been removed from clients, builds and CI.

## Project layout

```
backend/           Go API, embedded migrations (000001..000005), services & integration/load/scale tests
web/               React 18 + TypeScript + Vite web player and admin UI, Vitest tests, Playwright E2E script
clients/flutter/   Flutter client (Android/Windows/Linux), Riverpod, just_audio, media_kit, tests & UI smoke
deploy/docker/     Multi-stage Dockerfiles for backend (Go+FFmpeg, cross-arch support) and web (Node build -> Nginx)
docker-compose.hub.yml  Run prebuilt Docker Hub images (single repo <DOCKERHUB_USERNAME>/musicbox, backend-/web- tags)
.env.hub.example   Environment template for docker-compose.hub.yml (see scripts/init-hub-env.py)
deploy/nginx/      Hardened Nginx config (CSP/security headers, WS proxy, no token query logging, TLS example)
deploy/systemd/    Backup systemd service/timer examples
docs/              Deployment, backup/restore, upgrade, API + OpenAPI, user/admin guides, architecture, performance
scripts/           init-env, backup, atomic restore, smoke-stack, go-test-ci.py, cross-stack-verify.cjs, OpenAPI router-parity checker
docker-compose.yml Self-contained production stack (postgres + backend + web/nginx, named volumes, log rotation)
```

## Documentation index

- `PROJECT_PLAN.md` — goals, architecture decisions, phase delivery status, definition of done
- `ARCHITECTURE.md` — system design, modules, schema, security, player engines, deployment
- `TASKS.md` — phase-by-phase task checklist with verification notes and decisions log
- `CHANGELOG.md`, `VERSION`, `docs/release-checklist.md` — release notes, version, release gates & tag steps
- `docs/github-release-and-hub.md` — publishing to GitHub, secrets, client release & Docker Hub workflows, Hub compose usage
- `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md` — MIT license, private security reporting policy, contribution guide
- `docs/api/README.md`, `docs/api/openapi.yaml` — API guide and OpenAPI 3.1 specification
- `docs/user-guide.md` — end-user guide (web & Flutter apps)
- `docs/admin-guide.md` — server administrator guide (admin UI, roots, users, scans, logs) (incl. client download links)
- `docs/deployment/` — install/TLS/config reference, backup & restore, upgrade & rollback
- `docs/development/README.md` — dev environment, testing, scale benchmarks, conventions
- `docs/architecture/README.md` — package-level architecture notes
- `docs/performance.md` — measured load/scale/streaming/scanning results
- `docs/backend-optimization.md` — Go backend architecture audit, `pprof`/`benchstat` profiling and measured optimization results
- `docs/postgres-optimization.md` — measured PostgreSQL optimization: indexes, FK coverage, `EXPLAIN ANALYZE`, janitor `ctid` batches, DB growth, FTS/`pg_trgm`
- `clients/flutter/README.md`, `web/README.md` — client-specific build, capability and test guides

## License

Released under the **MIT License** — see `LICENSE`. Audio files remain on your filesystem and are never uploaded to third parties. No external streaming services, CDNs or web fonts are required at runtime. Third-party dependencies retain their respective licenses.

---

<p align="center"><a href="#russian">↑ Русская версия</a> · <a href="#english">↑ English version</a></p>
