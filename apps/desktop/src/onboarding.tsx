import { ProgressRing } from "./progress-ring";
import { HostingModeCards } from "./hosting-dashboard";
import { Button, Dialog } from "./ui";
import type { Language } from "./api";

export type HostingTour = {
  step: number;
  paused?: boolean;
  tunnelId?: number;
  publication?: string;
};
const key = "relay-hosting-onboarding";
export const firstTour: HostingTour = { step: 0 };
export function activeGuide(tour: HostingTour) {
  return !tour.paused && tour.step > 0 && tour.step < 7;
}
const lastStep = 7;

export function loadHostingTour(owner = ""): HostingTour {
  try {
    const stored = JSON.parse(localStorage.getItem(owner ? `${key}:${owner}` : key) ?? "null") as HostingTour | null;
    if (stored && Number.isInteger(stored.step) && stored.step >= 0 && stored.step <= lastStep) return stored;
  } catch { /* Start over if the stored preference is unreadable. */ }
  return firstTour;
}

export function storeHostingTour(tour: HostingTour, owner = "") {
  try { localStorage.setItem(owner ? `${key}:${owner}` : key, JSON.stringify(tour)); } catch { /* The guide remains usable in this session. */ }
}

const visitedAccounts = new Set<string>();

export function recordAccountVisit(owner: string) {
  const marker = `${key}:visited:${owner}`;
  let first = !visitedAccounts.has(owner);
  visitedAccounts.add(owner);
  try {
    first &&= localStorage.getItem(marker) === null;
    localStorage.setItem(marker, "1");
  } catch { /* Continue tracking visits until the app closes. */ }
  return first;
}

export function Welcome({ language, onStart, onGuide, onSkip, allowPermanent = true }: {
  language: Language; allowPermanent?: boolean; onStart: () => void; onGuide: () => void; onSkip: () => void;
}) {
  const ru = language === "ru";
  return <Dialog title={ru ? "Добро пожаловать в Relay" : "Welcome to Relay"} closeLabel={ru ? "Пропустить" : "Skip"} onClose={onSkip} wide>
    <div className="dialog-form welcome-content">
      <div className="welcome-statement">
        <h3>{ru ? "Ваши сайты. Где угодно." : "Your websites. Anywhere."}</h3>
        <p>{ru ? "Публикуйте свои сайты в интернете и делитесь HTTPS-ссылкой." : "Publish your sites online and share an HTTPS link."}</p>
      </div>
      <HostingModeCards language={language} allowPermanent={allowPermanent}/>
      <div className="quick-actions">
        <Button tone="primary" className="hosting-spotlight" onClick={onStart}>{ru ? "Начать" : "Get started"}</Button>
        <Button onClick={onGuide}>{ru ? "Посмотреть, как это работает" : "See how it works"}</Button>
        <Button tone="ghost" onClick={onSkip}>{ru ? "Пропустить обучение" : "Skip the guide"}</Button>
      </div>
    </div>
  </Dialog>;
}

export function HostingCoach({ tour, language, offersSites, publication, controlsShown, onChange, onFind, onChoose, onOpen, onPermanent, allowPermanent }: {
  tour: HostingTour; language: Language; offersSites: boolean; publication?: string; controlsShown?: boolean; allowPermanent: boolean;
  onChange: (tour: HostingTour) => void; onFind: () => void; onChoose: () => void;
  onOpen: () => void; onPermanent: () => void;
}) {
  const ru = language === "ru";
  if (tour.step === 0 || tour.step === lastStep) return null;
  if (tour.paused) return <Button tone="ghost" onClick={() => onChange({ ...tour, paused: false })}>
    {ru ? "Продолжить обучение" : "Resume guide"}
  </Button>;
  const descriptions = ru ? [
    "",
    offersSites ? "Relay нашёл локальные сайты. Выберите сайт или откройте папку проекта." : "Запустите локальный сайт или выберите папку готовой сборки.",
    "Выберите режим публикации. Для Live Hosting сайт должен работать на компьютере.",
    "Проверьте адрес и подтвердите публикацию. Ссылка появится, когда сайт будет опубликован.",
    "Сайт опубликован. Откройте ссылку и проверьте его в браузере.",
    "Откройте «Опубликованные сайты», чтобы остановить Live Hosting или обновить и откатить статическую сборку.",
    "Permanent Hosting сохраняет сайт в интернете, даже когда компьютер выключен.",
  ] : [
    "",
    offersSites ? "Relay found local sites. Choose a site or open a project folder." : "Start a local site or choose a build output folder.",
    "Choose a hosting mode. Live Hosting requires the site to be running on your computer.",
    "Check the address and confirm publication. The link appears once the site is published.",
    "Your site is published. Open the link and check it in your browser.",
    "Use Published Sites to stop Live Hosting or update and restore a permanent site.",
    "Permanent Hosting keeps a site online when your computer is off.",
  ];
  return <section className="hosting-coach" aria-label={ru ? "Обучение" : "Hosting guide"}>
    <ProgressRing value={tour.step} total={6} caption={`${tour.step}/6`} label={ru ? "Этап обучения" : "Guide progress"}/>
    <div className="coach-content">
      <p>{descriptions[tour.step]}</p>
      {publication && tour.step === 4 && !controlsShown && <code>{publication}</code>}
      <div className="quick-actions">
      {tour.step === 1 && <Button className="hosting-spotlight" onClick={onFind}>{ru ? "Локальные сайты" : "Local Sites"}</Button>}
      {tour.step <= 2 && <Button className={tour.step === 2 ? "hosting-spotlight" : ""} onClick={onChoose}>{ru ? "Выбрать режим" : "Choose mode"}</Button>}
      {tour.step === 4 && publication && !controlsShown && <Button className="hosting-spotlight" onClick={onOpen}>{ru ? "Открыть сайт" : "Open site"}</Button>}
      {tour.step === 5 && <Button onClick={() => onChange({ ...tour, step: 6 })}>{ru ? "Далее" : "Next"}</Button>}
      {tour.step === 6 && <Button className="hosting-spotlight" onClick={() => { if (allowPermanent) onPermanent(); onChange({ ...tour, step: 7 }); }}>{allowPermanent ? ru ? "Открыть Permanent Hosting" : "Open Permanent Hosting" : ru ? "Готово" : "Done"}</Button>}
      {tour.step > 1 && <Button tone="ghost" onClick={() => onChange({ ...tour, step: tour.step - 1 })}>{ru ? "Назад" : "Back"}</Button>}
      <Button tone="ghost" onClick={() => onChange({ ...tour, paused: true })}>{ru ? "Пропустить" : "Skip for now"}</Button>
      </div>
    </div>
  </section>;
}
