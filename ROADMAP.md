# Дорожная карта

| Этап | Результат |
| --- | --- |
| **1. Core Engine** | Собственный Go Gateway и Agent, CLI `share`, `doctor`, `token`, HTTPS/WSS, ограниченные HTTP-потоки, переподключение без смены адреса, проверка локального приложения и self-hosted конфигурация. Остановка foreground-туннеля через Ctrl+C или SIGTERM |
| **2. Desktop Experience · реализован** | Tauri 2, React/TypeScript, Vite, Tailwind, дизайн-токены, Zustand и TanStack Query, SQLite и Keychain. Защищённый IPC, автообнаружение на loopback, проекты, настройки, системное меню, темы, ru/en и Command Palette |
| **3. Developer Tools** | Traffic Inspector с маскировкой, лимитом хранения и режимом без записи. Поиск, HAR/JSON/cURL, подтверждение replay, WebSocket-трафик приложений, длительные SSE и CLI `list`, `stop`, `inspect`, `replay`, `mcp`. MCP с явной авторизацией публикации и недоверенным HTTP-содержимым |
| **4. Cloud Platform** | Control Plane и PostgreSQL, миграции, аккаунты, `relay login`, устройства, ротация, тарифы, Next.js-платформа, Access Rules, пароль и одноразовые ссылки, лимиты, QR, API и пользовательские домены с DNS-проверкой. Webhook Inbox с очередью, сроками хранения, проверками подписей и повторной доставкой |
| **5. Competitive Features** | Client Review в браузере, отзыв по элементам с опциональным SDK, скриншоты и подтверждение изменений. Network Lab, команды, роли, аудит и расширенная отладка |
| **6. Release** | Подписанный DMG macOS ARM64, серверные образы, установка и обновления, безопасное хранение секретов, аудит, нагрузка и память, полноценные проверки UX. Отдельная проверка Windows и Linux |

Подписки Free, Pro, Team и self-hosted станут политиками Control Plane. Платёжная интеграция запланирована после стабилизации ядра. Список критериев для внешнего запуска зафиксирован в [SECURITY.md](SECURITY.md).
