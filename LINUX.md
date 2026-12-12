# Relay 0.6.2 для Linux

Версия рассчитана на Linux x86_64 и aarch64: Ubuntu 22.04+, Debian 12+, Fedora 39+, Arch Linux и совместимые дистрибутивы. В GitHub Releases публикуются пакеты `.deb` и `.AppImage` для `amd64` и `arm64` (при локальной сборке также поддерживается `.rpm`). Внутренние экраны, темы, языки, проекты, публикации, автоматический экспорт Next.js, выбор поддоменов Relay Cloud (`RELAY_CLOUD_URL`) и обучение используют тот же интерфейс Relay, что и на macOS и Windows. Клавиатурные сочетания используют `Ctrl`.

## Зависимости и системный трей

- **WebKitGTK 4.1 и GTK 3** — отрисовка окна и системных модальных диалогов подтверждения и ввода токена, привязанных к главному окну.
- **Ayatana AppIndicator (`libayatana-appindicator3-1` / `libayatana-appindicator-gtk3`)** — значок системного трея. В GNOME Shell для отображения трея требуется расширение AppIndicator (например, *AppIndicator and KStatusNotifierItem Support*). Если трей недоступен, повторный запуск `relay-desktop` переводит фокус на уже открытое окно.
- **Secret Service (`org.freedesktop.secrets`)** — системная связка ключей для токенов устройств (GNOME Keyring, KWallet, KeePassXC с включённой интеграцией Secret Service). Провайдер должен быть запущен и разблокирован.
- На системах с проприетарным драйвером NVIDIA при отсутствии переменной `WEBKIT_DISABLE_DMABUF_RENDERER` приложение автоматически выставляет `WEBKIT_DISABLE_DMABUF_RENDERER=1` до инициализации WebKitGTK.

Выберите работающий HTTP-сайт в **Локальных сайтах** и нажмите **Опубликовать**. Поиск локальных сервисов выполняется чтением `/proc/net/tcp`, `/proc/net/tcp6` и `/proc/<pid>/fd` только для процессов текущего пользователя. Общие инструкции приведены в [HOSTING.md](HOSTING.md).

## CLI, MCP и `relay-cloudflared`

При установке `.deb` или `.rpm` бинарные файлы устанавливаются в `/usr/bin`:

- `/usr/bin/relay-desktop` — графическое приложение;
- `/usr/bin/relay-agent` — CLI и MCP-сервер;
- `/usr/bin/relay-cloudflared` — встроенный `cloudflared` версии `2026.11.2`. Имя изменено на `relay-cloudflared`, чтобы пакет не конфликтовал с системным пакетом `cloudflared`.

В `.AppImage` те же бинарные файлы находятся внутри образа.

```sh
relay-agent discover --json
relay-agent share 3000
relay-agent list --json
relay-agent stop 3000
```

Команды общего состояния подключаются к Unix-сокету `$XDG_DATA_HOME/dev.relay.desktop/control.sock` (по умолчанию `~/.local/share/dev.relay.desktop/control.sock`, права `0600` в каталоге `0700`) и требуют открытого Relay Desktop. Публикация через CLI и MCP требует подтверждения в нативном GTK-диалоге. MCP запускается командой `relay-agent mcp` по stdio.

## Сборка

На Ubuntu 24.04 / Debian 12+ установите системные зависимости:

```sh
sudo apt-get update
sudo apt-get install -y \
  libwebkit2gtk-4.1-dev libgtk-3-dev libayatana-appindicator3-dev \
  librsvg2-dev libdbus-1-dev patchelf file xdg-utils rpm
```

Также нужны Rust `1.100.1`, Go из `go.mod`, Node.js 26 и pnpm `11.25.0`. Сборка загружает закреплённый `cloudflared` и проверяет его SHA‑256 до упаковки. [Официальный выпуск Cloudflare](https://github.com/cloudflare/cloudflared/releases/tag/2026.11.2)

```sh
cd apps/desktop
pnpm install --frozen-lockfile
pnpm lint
pnpm build
pnpm sidecar
node node_modules/@tauri-apps/cli/tauri.js build --bundles deb,rpm,appimage -- --locked
```

Пакеты появляются в `apps/desktop/src-tauri/target/release/bundle/{deb,rpm,appimage}/`.

## CI, релизы и подпись пакетов

Сборка GitHub Actions (`.github/workflows/desktop.yml`) собирает `.deb` и `.AppImage` для `amd64` (`ubuntu-24.04`) и `arm64` (`ubuntu-24.04-arm`) с `RELAY_CLOUD_URL` (по умолчанию `https://relayhost.ru`), прогоняет тесты Go, Rust (включая интеграционный тест Secret Service под `dbus-run-session` + `gnome-keyring-daemon`), проверяет состав пакетов, устанавливает `.deb` и выполняет smoke-тест `tests/desktop-linux.mjs` под `xvfb-run`. При пуше тега `v*` (или ручном запуске `workflow_dispatch` с указанием `release_tag`) workflow публикует `Relay-<version>-Cloud-Linux-{amd64,arm64}.{deb,AppImage}` и `SHA256SUMS-Linux.txt` в GitHub Releases рядом со сборками macOS и Windows. Криптографическая подпись `.deb`/`.AppImage` в проекте пока отсутствует.
