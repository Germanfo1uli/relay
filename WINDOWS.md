# Relay 0.4.0 для Windows

Версия рассчитана на Windows 10/11 x64 с Microsoft Edge WebView2. Установщик NSIS работает в профиле текущего пользователя. При отсутствии WebView2 установщик загружает официальный компонент Microsoft. Внутренние экраны, темы, языки, проекты, публикации и обучение используют тот же интерфейс Relay, что и на macOS. Оконная рамка, системные диалоги и хранилище токенов предоставляются Windows. Клавиатурные сочетания используют Ctrl. [Требования Tauri и WebView2](https://v2.tauri.app/distribute/windows-installer/)

Выберите работающий HTTP-сайт в **Локальных сайтах** и нажмите **Опубликовать**. Сторонние провайдеры остаются временными и могут быть недоступны. Подключение к собственному Gateway, сохранение токенов, настройки и проекты доступны в приложении. Общие инструкции приведены в [HOSTING.md](HOSTING.md).

## CLI и MCP

`relay-agent.exe` находится рядом с `relay-desktop.exe` в папке установки. В PowerShell используйте полный путь либо перейдите в папку установки:

```powershell
.\relay-agent.exe discover --json
.\relay-agent.exe share 3000
.\relay-agent.exe list --json
.\relay-agent.exe stop 3000
```

Команды общего состояния требуют открытого Relay. Публикация через CLI и MCP требует подтверждения в системном диалоге. MCP запускается командой `relay-agent.exe mcp` по stdio. Optimized Preview и локальный прототип Permanent Hosting используют CLI из [HOSTING.md](HOSTING.md) и поддерживают те же сценарии.

## Сборка

Нужны сборочные инструменты MSVC, Rust, Go из `go.mod`, Node.js 26 и pnpm 11.25.0. Сборка загружает закреплённый `cloudflared` и проверяет его SHA‑256 до упаковки. [Официальный выпуск Cloudflare](https://github.com/cloudflare/cloudflared/releases/tag/2026.11.2)

```powershell
cd apps/desktop
pnpm install --frozen-lockfile
pnpm lint
pnpm desktop:build
```

Установщик появляется в `apps/desktop/src-tauri/target/release/bundle/nsis/`. Сборка GitHub Actions устанавливает его в чистую папку, проверяет CLI, поиск локального сайта и отрисовку общих экранов в WebView2. Сертификат для подписи Windows в проекте пока отсутствует.
