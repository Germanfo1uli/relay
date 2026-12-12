import { Activity, FolderClosed, Globe2, LayoutGrid, RadioTower, Settings2, SquareTerminal } from "lucide-react";
import type { Health, Language, Page } from "./api";
import type { T } from "./i18n";
import { Brand } from "./ui";

const sections = [
  ["home", LayoutGrid],
  ["services", SquareTerminal],
  ["tunnels", Globe2],
  ["projects", FolderClosed],
  ["overview", Activity],
] as const;

export function sectionName(page: Page, t: T, language: Language) {
  if (page === "overview") return language === "ru" ? "Диагностика" : "Diagnostics";
  if (page === "home") return language === "ru" ? "Обзор" : "Overview";
  return t(page);
}

export function NavigationRail({ page, t, language, health, onNavigate, onGateway, spotlight }: {
  page: Page; t: T; language: Language; health: Health;
  onNavigate: (page: Page) => void; onGateway: () => void; spotlight?: Page;
}) {
  const button = (item: Page, Icon: typeof Settings2) => {
    const label = sectionName(item, t, language);
    return <button key={item} aria-current={page === item ? "page" : undefined} aria-label={label}
      className={item === "settings" ? "side-settings" : spotlight === item ? "hosting-spotlight" : undefined}
      title={label} onClick={() => onNavigate(item)}>
      <Icon size={20} strokeWidth={1.7}/><span className="sr-only">{label}</span>
    </button>;
  };
  return <aside className="sidebar navigation-rail">
    <button className="rail-brand" onClick={() => onNavigate("home")} aria-label="Relay" title="Relay"><Brand/></button>
    <nav aria-label={t("workspace")}>{sections.map(([item, icon]) => button(item, icon))}</nav>
    <div className="rail-bottom">
      <button className="rail-health side-gateway" title={t("gateway")} aria-label={t("gateway")} onClick={onGateway}>
        <RadioTower size={20} strokeWidth={1.7}/><span className={`rail-status ${health.state}`}/>
      </button>
      {button("settings", Settings2)}
    </div>
  </aside>;
}
