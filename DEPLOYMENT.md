# Развёртывание Relay

## Relay Cloud для Live Hosting

Сборка в `infra/cloud` предназначена для закрытого пилота на Debian 13 или Ubuntu 24.04 LTS. Нужны Linux VPS с публичным IPv4 и доступом по SSH, Docker Engine с Compose, отдельные регистрируемые домены для управления и туннелей, права на DNS и адрес для получения сообщений ACME и жалоб. Подготовьте DNS A для управляющего имени и wildcard A для туннелей. Откройте входящие TCP 80 и 443. Для варианта Caddy в репозитории понадобятся Zone Read и DNS Edit для обеих зон Relay в Cloudflare. Передайте этот токен скрипту на сервере через защищённый ввод. [Caddy и wildcard-сертификаты](https://caddyserver.com/docs/caddyfile/patterns#wildcard-certificates)

```sh
cd /srv/relay/infra/cloud
sudo ./install.sh
sudo docker compose exec gateway /relay-gateway admin issue-invite my-team
```

Скрипт проверяет окружение и DNS, создаёт файлы секретов в `/etc/relay-cloud`, валидирует Compose и Caddy, запускает контейнеры и ждёт проверяемый HTTPS. Caddy обновляет сертификаты автоматически. Gateway и PostgreSQL не публикуют свои порты на хосте. Схема создаётся при старте под блокировкой миграций. Сгенерированное приглашение действительно 20 минут и используется один раз. Передайте его участнику по закрытому каналу. Сессия управления действительна 30 дней.

### Обслуживание пилота

- Проверяйте HTTPS `GET /_relay/v1/healthz` с отдельного мониторинга. HTTP 204 означает, что Gateway отвечает и может подключиться к PostgreSQL. `docker compose ps` и `docker compose logs gateway caddy` помогают локализовать сбой.
- Храните резервные копии PostgreSQL и Caddy отдельно от VPS. Для базы используйте `sudo ./backup.sh /private/backups/relay-0.3.dump`. Проверяйте восстановление командой `pg_restore` в отдельную пустую базу. Роль `relay_app` должна существовать перед восстановлением её объектов.
- Перед обновлением сохраните дамп, версию Git и текущие теги образов. Замените исходники соответствующим коммитом, задайте новый `RELAY_RELEASE`, затем выполните `docker compose build` и `docker compose up -d --wait`. Для отката верните прежние исходники и тег, затем запустите `docker compose up -d --no-build --wait`. Для будущих несовместимых миграций откат базы потребует проверенной резервной копии.
- Оператор может отозвать ссылку и остановить активный туннель командой `docker compose exec gateway /relay-gateway admin block ИМЯ`. Команда `admin revoke-sessions АККАУНТ` отзывает управляющие сессии аккаунта. Уже выданные токены туннелей отзываются по имени отдельно. Публичный пункт сбора жалоб оператор публикует на своём домене.
- Для независимых аккаунтов требуется включённый в Public Suffix List домен туннелей, клиенты с актуальным списком и отдельный аудит безопасности. Поставляемый Compose оставляет один аккаунт и регистрацию только по приглашениям. [Public Suffix List](https://publicsuffix.org/)

Контрольный API принимает `POST /_relay/v1/cloud/enroll` с одноразовым приглашением. Остальные операции требуют Bearer-токен сессии. `POST /_relay/v1/cloud/tunnels` выделяет имя и однократно возвращает токен Agent, `GET` по этому пути возвращает список владельца, `DELETE /_relay/v1/cloud/tunnels/{name}` отзывает туннель. Режимы серверного API `public`, `password` и `temporary`. В режиме `password` API генерирует пароль для HTTP Basic с именем `relay`. В `temporary` передайте `ttlSeconds` от 60 до 604800. Desktop публикует в режиме `public`.

Публичный VPS для Relay Cloud ещё отсутствует. Перед объявлением пилота доступным проверьте выдачу wildcard-сертификата, HTTP, WebSocket, SSE, окончание временной ссылки и отзыв из независимой сети. Затем повторите Next.js-сценарий с компьютера разработчика и другого подключения.

### Отдельная инфраструктура статических сайтов

Для Permanent Hosting нужен отдельный регистрируемый домен статического контента, wildcard DNS и отдельная зона TLS, место под версии сборок и внешнее резервное хранилище. Локальный файловый сервер 0.4 запускается отдельно от Gateway и управляющего API. В текущем Compose публичный статический endpoint отсутствует. Перед публичным запуском нужны проверка изоляции origin по сайтам, аутентифицированная удалённая загрузка, квоты диска и процедура удаления. Последовательность локальной проверки описана в [HOSTING.md](HOSTING.md).

## Прежний режим с реестром устройств

## Что понадобится

Нужны VPS с Docker Engine и Docker Compose, два разных регистрируемых домена и права менять их DNS. Откройте TCP 80 и 443 на VPS. Порт Go-шлюза 8080 остаётся внутри частной Docker-сети. Выберите подсеть, свободную на VPS. Приложения разработчиков по-прежнему слушают только на loopback своих устройств.

В командах ниже корень репозитория на VPS — `/srv/relay`. Пример использует `control.relay-control.example` и `relay-tunnels.example`. Подставьте ваши DNS-имена.

| Запись | Значение |
| --- | --- |
| `control.relay-control.example` | DNS A на IPv4 VPS, AAAA при настроенном IPv6 |
| `*.relay-tunnels.example` | DNS A на IPv4 VPS, AAAA при настроенном IPv6 |

Оставьте записи в режиме DNS only, если используете DNS-провайдера с проксированием. В схеме Relay доверенным входом остаётся ваш Caddy.

## Сертификаты DNS-01

Caddy читает две пары PEM из `infra/tls/`. Для wildcard нужен ACME DNS-01. Используйте DNS-плагин вашего провайдера для Certbot или эквивалентный ACME-клиент. Ниже пример Certbot с плагином Cloudflare. Создайте файл учётных данных с правами 0600, содержащий `dns_cloudflare_api_token`, и выдайте токену право редактирования DNS только для двух используемых зон. [Документация плагина Certbot](https://certbot-dns-cloudflare.readthedocs.io/en/stable/)

```sh
cd /srv/relay/infra
cp .env.example .env
# Измените домены и при необходимости частную подсеть в .env.
set -a
. ./.env
set +a

sudo certbot certonly --dns-cloudflare \
  --dns-cloudflare-credentials /root/.secrets/relay-dns.ini \
  --cert-name relay-control -d "$RELAY_CONTROL_HOST"

sudo certbot certonly --dns-cloudflare \
  --dns-cloudflare-credentials /root/.secrets/relay-dns.ini \
  --cert-name relay-tunnels -d "*.$RELAY_PUBLIC_DOMAIN"
```

Скопируйте полные цепочки и приватные ключи. Для rootless Docker настройте владельца или ACL так, чтобы только оператор и Caddy имели доступ к ключам. Секреты DNS остаются на VPS вне контейнеров.

```sh
sudo install -d -m 0755 /srv/relay/infra/tls
sudo install -m 0644 /etc/letsencrypt/live/relay-control/fullchain.pem /srv/relay/infra/tls/control.crt
sudo install -m 0600 /etc/letsencrypt/live/relay-control/privkey.pem /srv/relay/infra/tls/control.key
sudo install -m 0644 /etc/letsencrypt/live/relay-tunnels/fullchain.pem /srv/relay/infra/tls/tunnels.crt
sudo install -m 0600 /etc/letsencrypt/live/relay-tunnels/privkey.pem /srv/relay/infra/tls/tunnels.key
```

При первом развёртывании следите за сроком действия. Для регулярного обновления используйте таймер Certbot и deploy hook, который повторяет эти четыре команды после успешного `certbot renew`, затем выполняет `docker compose restart caddy` из `/srv/relay/infra`. Перезапуск Caddy разрывает WSS, агенты регистрируют прежние имена снова. Проверьте план обновления тестом `certbot renew --dry-run` и проверкой `relay doctor`. [Руководство Certbot](https://eff-certbot.readthedocs.io/en/stable/using.html#renewing-certificates)

## Учётные данные

На рабочем компьютере соберите CLI и сгенерируйте пару токен–дайджест.

```sh
mkdir -p bin
go build -o bin/relay ./cmd/relay
bin/relay token
```

Сохраните токен в отдельном файле с правами 0600 на компьютере агента. Передайте на VPS только выведенный SHA-256. Скопируйте `infra/devices.example.json` в `infra/devices.json` и замените маркер на этот SHA-256. Имя в поле `tunnel` должно совпасть с аргументом `--name`. Для каждого имени создавайте отдельный токен. Файл дайджестов должен читаться пользователем 65532 внутри контейнера. Например, на обычном Docker используйте владельца root и режим 0644.

## Запуск и проверка

```sh
cd /srv/relay/infra
docker compose config -q
docker compose up -d --build
docker compose ps
docker compose logs -f gateway caddy
```

Healthcheck контейнера проверяет локальный TCP listener. С компьютера агента выполните полноценную проверку маршрута, имени и цепочки TLS.

```sh
bin/relay doctor --server https://control.relay-control.example
RELAY_TOKEN_FILE=/path/to/device-token bin/relay share 3000 \
  --server https://control.relay-control.example --name portfolio
```

Откройте напечатанный HTTPS-адрес с другого устройства или сети и убедитесь, что ответ приходит от нужного приложения. После Ctrl+C адрес должен вернуть HTTP 404. При результате HTTP 502 убедитесь, что выбранное приложение доступно на `127.0.0.1:3000` на компьютере агента.

## Ротация, обновление и восстановление

- Для отзыва или замены устройства обновите запись в `devices.json` и выполните `docker compose up -d --force-recreate gateway`. Действующие агенты переподключатся. Отозванный токен получит HTTP 401.
- Сохраняйте в зашифрованной резервной копии конфигурацию Compose, `.env`, реестр устройств, цепочки и приватные ключи или исходное хранилище ACME-клиента. Токены агентов восстанавливаются отдельно на компьютерах разработчиков.
- Для обновления зафиксируйте прежнюю версию исходников и образов, соберите новую версию образа и примените `docker compose up -d --build`. Проверьте `relay doctor` и действующий туннель. Для отката восстановите предыдущую версию конфигурации и пересоздайте контейнеры.
- После сбоя перенесите конфигурацию и сертификаты на новый VPS, проверьте DNS и запустите Compose. Имена генерируются из конфигурации и сохранятся при прежних записях. Активные соединения восстановят агенты.
- Для прямого запуска без Caddy соберите `./cmd/relay-gateway`. Укажите `--listen`, `--control-host`, `--public-domain`, `--devices`, `--tls-cert`, `--tls-key` и при нестандартном внешнем порте `--public-port`. Сертификат прямого режима должен покрывать оба имени, включая wildcard.

Аккаунты, миграции PostgreSQL, облачное хранение и HA относятся к следующим этапам. Для Phase 1 резервируется конфигурация одного шлюза.

## Relay Cloud 0.5

Для первого запуска используйте [DEPLOYMENT_CHECKLIST.md](DEPLOYMENT_CHECKLIST.md) и `infra/cloud/.env.example`. `install.sh --configure-only` создаёт закрытые файлы, затем останавливается после проверки Compose. После готовности DNS из этой же папки выполните:

```sh
sudo docker compose --parallel 1 build gateway caddy
sudo docker compose run --rm --no-deps caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
sudo docker compose up -d --wait --wait-timeout 90
```

Контейнеры имеют стартовые лимиты памяти 192 МиБ для Caddy, 384 МиБ для Gateway и 512 МиБ для PostgreSQL. У Go задан мягкий лимит кучи, PostgreSQL использует 96 МБ `shared_buffers`, 24 соединения БД и 2 МБ `work_mem`. В профиле на 4 ГБ можно поднять лимиты параметрами из примера без изменения архитектуры. Порты TCP 80/443 публикует Caddy. PostgreSQL остаётся во внутренней сети, Gateway проверяет точный адрес Caddy. Для собственного подсетевого диапазона задайте `RELAY_EDGE_SUBNET`, `RELAY_CADDY_IP` и `RELAY_GATEWAY_IP`. [Лимиты Compose](https://docs.docker.com/reference/compose-file/services/) · [Параметры памяти PostgreSQL](https://www.postgresql.org/docs/18/runtime-config-resource.html)

Только управляющий домен принимает запросы на управление, приглашения и WSS. Статика получает имена `static-…` в отдельном домене публикаций. Развёртывание рассчитано на один аккаунт и один процесс Gateway с локальным томом. PostgreSQL переключает активную версию транзакционно. Приложение хранит четыре версии сайта и до восьми сайтов на аккаунт. Текущая квота хранения по умолчанию составляет 2 ГиБ. Статический путь поддерживает ETag, одиночный Range и явный SPA fallback, Caddy сжимает подходящие ответы gzip/zstd. Для пилота выбран штатный кодек Caddy и сохранены исходные файлы. Brotli отдельно не добавлен. Live Hosting отдаёт private, no-store. [Проксирование Caddy](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)

```sh
sudo docker compose exec gateway /relay-gateway admin issue-invite owner
sudo docker compose exec gateway /relay-gateway admin block-site STATIC_NAME
sudo docker compose exec gateway /relay-gateway admin block LIVE_NAME
sudo docker compose exec gateway /relay-gateway admin revoke-sessions owner
```

Статический сайт, отключённый оператором, исчезает с публичного адреса. Его версии остаются до удаления. Публичный кэш может хранить уже полученный неизменяемый ресурс до 60 секунд. HTML перепроверяется. Ротация приглашений и сессий отделена от отзыва устройства.

### Резервные копии, восстановление и обновление

`backup.sh /private/backups/relay-0.5.tar` кратковременно останавливает Gateway и Caddy, выгружает PostgreSQL, архивирует статический том и сертификаты Caddy, записывает SHA-256 и возобновляет работу. Операция требует свободного места для временных архивов. Архив содержит TLS-ключи и должен храниться зашифрованным вне VPS. Секреты запуска из `/etc/relay-cloud` и `.env` резервируются отдельно.

`restore.sh /private/backups/relay-0.5.tar --verify` проверяет структуру и суммы. `--fresh-install` применяйте только к отдельной новой установке с пустой базой и томом сайтов. При ошибке процедуры оставьте приём трафика выключенным до диагностики. После восстановления сверяйте контрольную страницу, учётные записи, доступность опубликованного сайта и цепочку TLS. [pg_restore](https://www.postgresql.org/docs/18/app-pgrestore.html)

`update.sh RELEASE [/private/backups/new-relay.tar]` создаёт резервную копию (при отсутствии второго аргумента сохраняет архив в `/var/backups/relay-cloud/` с правами `0700`), скачивает готовые multi-arch образы новой версии из GHCR, проверяет `Caddyfile`, переключает контейнеры и проверяет HTTPS `/_relay/v1/healthz`. Если запуск не прошёл, скрипт автоматически возвращает `.env.previous`. Для ручного отката используется `rollback.sh --compatible-schema`. Для несовместимых схем БД нужен отдельный режим восстановления из резервной копии (`restore.sh`).

### Готовые образы GHCR и быстрая установка/обновление

Workflow [`.github/workflows/server.yml`](.github/workflows/server.yml) прогоняет тесты с PostgreSQL 18, валидирует `infra/cloud/Caddyfile` и публикует multi-arch (`linux/amd64`, `linux/arm64`) образы в GitHub Container Registry:

- `ghcr.io/germanfo1uli/relay-cloud-gateway:<версия>` — Go Gateway и раздача статических сборок;
- `ghcr.io/germanfo1uli/relay-cloud-edge:<версия>` — Caddy 2.11.9 с предсобранным модулем `caddy-dns/cloudflare` (перекомпиляция `xcaddy` на VPS больше не требуется).

Образы публикуются с тегом версии (например `0.6.2`) и `latest` при пуше тега `v*`, с тегом `main` при пуше в `main`, а также по ручному `workflow_dispatch`. Если пакеты в GHCR закрыты, выполните на VPS один раз `echo "$GHCR_TOKEN" | sudo docker login ghcr.io -u <github-user> --password-stdin` с токеном `read:packages`. Для публичных пакетов вход не нужен.

**Чистая установка на новый VPS (Debian 13 или Ubuntu 24.04 LTS):**

```sh
cd /srv/relay/infra/cloud
sudo ./prepare-debian.sh relayhost.ru relayhost.online   # ставит Docker и заранее скачивает образы из GHCR
sudo ./install.sh                                        # настраивает домены, секреты, проверяет Caddy и запускает стек
```

При необходимости собрать образы локально на VPS (без GHCR) передайте флаг `--build` в `prepare-debian.sh`, `install.sh` или `update.sh` (в `.env` запишется пустой `RELAY_IMAGE_PREFIX=`).

**Обновление поверх уже работающего Relay Cloud VPS:**

```sh
cd /srv/relay
git pull --ff-only
cd infra/cloud
sudo ./update.sh 0.6.2          # или: sudo ./install.sh --update 0.6.2
```

Скрипт сохраняет действующие домены, `/etc/relay-cloud`, PostgreSQL, статические публикации и TLS-сертификаты:
1. Создаёт полный бэкап (PostgreSQL + `static_data` + `caddy_data` + `SHA256SUMS`) в `/var/backups/relay-cloud/` (или по явно указанному пути вторым аргументом).
2. Сохраняет текущую конфигурацию в `.env.previous`. Если сервер раньше работал на локально собранных образах без `RELAY_IMAGE_PREFIX`, в `.env.previous` автоматически фиксируется `RELAY_IMAGE_PREFIX=`, чтобы `rollback.sh --compatible-schema` мог вернуть прежние локальные образы без обращения к сети.
3. Скачивает новые образы из GHCR, валидирует `Caddyfile` и переключает контейнеры без пересборки (`--no-build`), после чего проверяет `https://<RELAY_CONTROL_HOST>/_relay/v1/healthz`.

### Локальный прогон

`compose.local.yaml` использует внутренний CA и открывает порт 18443 только на 127.0.0.1. После запуска `tests/cloud-pilot.py` проверяет HTTPS с выгруженным корневым сертификатом. Образ production Caddy проверяйте отдельно. Внешний WAN и DNS-01 в локальный прогон не входят.


## Парольные аккаунты и почта

В многопользовательском режиме шлюз принимает регистрацию по email, имени пользователя (`username`) и паролю с подтверждением почты 6-значным кодом, двухэтапным входом по одноразовому коду и сбросом пароля по почте. Многопользовательский режим включается флагом `--shared-tenants` или переменной `RELAY_SHARED_TENANTS=true` в Cloud Compose и требует отдельного домена публикаций из Public Suffix List. На тестовой машине можно использовать `--local-accounts` вместе с `--shared-tenants`, прямым TLS на loopback, управляющим доменом `.test` и доменом публикаций `relay.localhost`. Дополнительный флаг `--local-public-port 58444` открывает HTTP-ссылки сайтов только на 127.0.0.1. Вход и подключение агентов используют отдельный HTTPS-порт.

### Переменные окружения для отправки писем

| Переменная | Назначение | Значение по умолчанию |
| --- | --- | --- |
| `RELAY_MAIL_DRIVER` | Драйвер отправки: `console` (вывод писем и кодов в stdout, без сети) или `brevo` (Brevo Transactional Email API) | `console` |
| `RELAY_BREVO_API_KEY` | API-ключ Brevo (`api-key`). Обязателен при `RELAY_MAIL_DRIVER=brevo` | — |
| `RELAY_MAIL_FROM_EMAIL` | Адрес отправителя (например, `noreply@relayhost.online`). Обязателен при `RELAY_MAIL_DRIVER=brevo` | — |
| `RELAY_MAIL_FROM_NAME` | Имя отправителя в письмах | `Relay` |

При `RELAY_MAIL_DRIVER=brevo` шлюз выполняет fail-fast проверку при запуске и завершается с ошибкой, если не заданы `RELAY_BREVO_API_KEY` или корректный `RELAY_MAIL_FROM_EMAIL`.

Оператор создаёт подтверждённую учётную запись командой `relay-gateway admin [флаги шлюза] create-admin EMAIL [USERNAME]` или `create-user EMAIL [USERNAME]`. Передайте пароль (от 12 символов) по stdin из защищённого источника. Если указать `USERNAME` существующего аккаунта по приглашению без email/пароля, команда привяжет к нему email и пароль, сохранив владельца и адреса сайтов.

Лимит одного активного Live-хоста для роли `user` проверяется на шлюзе при подключении агента. Разворачивайте одну активную реплику Gateway на общий домен публикаций, как в текущем Compose. Для этого сценария PostgreSQL хранит аккаунты и публикации, а одна реплика Gateway держит соединения и учитывает активные слоты. Постоянные публикации доступны только роли `admin`.
