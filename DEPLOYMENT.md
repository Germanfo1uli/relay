# Самостоятельное развёртывание Relay Phase 1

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
