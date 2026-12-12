import { BookOpen, CircleHelp } from "lucide-react";
import type { Language } from "./api";
import { macDesktop } from "./platform";
import { Button } from "./ui";

export function Handbook({ language, onGuide, onPublish, onDiagnostics }: {
  language: Language; onGuide: () => void; onPublish: () => void; onDiagnostics: () => void;
}) {
  const ru = language === "ru";
  const articles = ru ? [
    ["Как опубликовать локальный сайт?", "Откройте «Локальные сайты», выберите запущенный проект, проверьте адрес и подтвердите публикацию. Ссылка работает, пока проект и Relay запущены."],
    ["Как оставить сайт в интернете после выключения компьютера?", "Выберите Permanent Hosting. Укажите папку проекта или готовую сборку с index.html. Если проект нужно собрать, нажмите «Собрать и опубликовать». Relay установит недостающие зависимости Next.js и подготовит статическую сборку."],
    ["Что делать, если Next.js нужен сервер?", "Нажмите «Собрать и запустить для Live Hosting». Когда предпросмотр готов, подтвердите публикацию. Оставьте компьютер и Relay включёнными, чтобы ссылка работала."],
    ["Как изменить адрес сайта?", "Откройте меню публикации и выберите «Домены». Введите новое имя, дождитесь проверки и подтвердите смену. Старые ссылки могут перестать работать. Если шлюз пока не поддерживает выбор имени, случайный адрес можно выбрать вручную."],
    ["Как обновить или откатить сайт?", "Выберите постоянный сайт в «Опубликованных сайтах». Через «Обновить» загрузите новую сборку. В «Версиях» можно вернуть предыдущую."],
    ["Что делать, если сборка или публикация не удалась?", "Откройте «Подробнее» в сообщении об ошибке. Если недоступен Relay Cloud, проверьте соединение в «Диагностике». Для отклонённого HMR Next.js добавьте в allowedDevOrigins только имя своей публикации."],
  ] : [
    ["How do I publish a local site?", "Open Local Sites, choose a running project, check its address and confirm publication. The link stays online while the project and Relay are running."],
    [`How do I keep a site online when ${macDesktop ? "this Mac" : "my computer"} is off?`, "Choose Permanent Hosting and select a project folder or a build with index.html. If the project needs a build, choose Build and publish. Relay installs missing Next.js dependencies and generates the static export."],
    ["What if Next.js needs a server?", "Choose Build and start for Live Hosting. Once the preview is ready, confirm publication. Keep the computer and Relay running while you need the link."],
    ["How do I change a site address?", "Open the publication menu and choose Domains. Enter a new name, wait for availability and confirm the change. Old links may stop working. If the gateway has no custom address support, you can explicitly opt in to a random link."],
    ["How do I update or restore a site?", "Select a permanent site in Published Sites. Use Update to upload a build or Versions to restore a previous release."],
    ["What if a build or publication fails?", "Open Details in the error message. If Relay Cloud is unavailable, check the connection in Diagnostics. If Next.js rejects HMR, add only your publication hostname to allowedDevOrigins."],
  ];
  return <section className="handbook" aria-labelledby="handbook-title">
    <header><span className="metric-icon"><BookOpen size={19}/></span><h2 id="handbook-title" tabIndex={-1}>{ru ? "Справочник" : "Handbook"}</h2></header>
    {articles.map(([question, answer]) => <details key={question}><summary>{question}</summary><p>{answer}</p></details>)}
    <div className="quick-actions">
      <Button icon={CircleHelp} onClick={onGuide}>{ru ? "Включить подсказки" : "Turn on hints"}</Button>
      <Button onClick={onPublish}>{ru ? "Новая публикация" : "New publication"}</Button>
      <Button tone="ghost" onClick={onDiagnostics}>{ru ? "Диагностика" : "Diagnostics"}</Button>
    </div>
  </section>;
}
