# Relay

[Relay для Windows](WINDOWS.md) · **Relay 0.5, закрытый пилот.** [Перечень для развёртывания](DEPLOYMENT_CHECKLIST.md). Инструкция по Live Hosting, Optimized Preview и локальному Permanent Hosting находится в [HOSTING.md](HOSTING.md).

Relay публикует явно выбранный HTTP-сервис с loopback. В Relay Desktop 0.3 начните с **Локальные сервисы → Опубликовать**. Быстрая публикация использует Cloudflare Quick Tunnel и выдаёт временную ссылку после проверки ответа вашего сайта.

Свой Gateway использует Go Agent и исходящее WSS-соединение. PostgreSQL Control Plane можно развернуть в режиме пилота по приглашениям. Общедоступный Relay Cloud пока не развёрнут. [Установка и первый туннель](DESKTOP.md) · [Развёртывание](DEPLOYMENT.md)

## Запуск локальной проверки

На macOS Apple Silicon нужны Go 1.27.4, Python 3 и OpenSSL. Скрипт собирает обе программы, создаёт тестовый сертификат во временном каталоге, запускает отдельное HTTP-приложение на loopback и проверяет его доступность через HTTPS. Для теста используются только адреса `127.0.0.1`, а проверка TLS остаётся включённой.

```sh
python3 tests/smoke.py
go test -race -v ./...
go vet ./...
```

При наличии Caddy можно прогнать тот же сценарий через конфигурацию из `infra/`.

```sh
python3 tests/smoke.py --caddy "$(command -v caddy)"
```

## Публикация через свой Gateway

Сначала разверните шлюз, создайте отдельный токен устройства и зарезервируйте имя туннеля по инструкции развёртывания. Затем запустите приложение, например на `127.0.0.1:3000`.

```sh
mkdir -p bin
go build -o bin/relay ./cmd/relay
bin/relay doctor --server https://control.relay-control.example
RELAY_TOKEN_FILE=/path/to/device-token bin/relay share 3000 \
  --server https://control.relay-control.example --name portfolio --json
```

Когда Gateway зарегистрирует сессию, агент выдаст событие `connected` с полем `public_url`. Для интерактивного вывода адреса уберите `--json`. Остановите туннель с помощью Ctrl+C или SIGTERM.

Активную ссылку может открыть любой, кто знает адрес. Публикуйте только данные, предназначенные для получателей ссылки. Подготовка к многопользовательской эксплуатации описана в [модели угроз](SECURITY.md).

## Документация

- [Развёртывание, DNS, HTTPS и восстановление](DEPLOYMENT.md)
- [Архитектура и ограничения Phase 1](ARCHITECTURE.md)
- [Сетевой протокол](packages/protocol/README.md)
- [Результаты измерений](BENCHMARKS.md)
- [План развития](ROADMAP.md)
