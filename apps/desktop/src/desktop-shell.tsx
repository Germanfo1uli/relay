import { Activity, FolderClosed, Globe2, LayoutGrid, Network, Settings2, SquareTerminal, UserRound } from "lucide-react";
import type { Language, Page } from "./api";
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
  if (page === "domains") return language === "ru" ? "Домены" : "Domains";
  if (page === "profile") return language === "ru" ? "Профиль" : "Profile";
  return t(page);
}

export function NavigationRail({ page, t, language, onNavigate, spotlight, showProfile, showDomains }: {
  page: Page; t: T; language: Language; onNavigate: (page: Page) => void; spotlight?: Page; showProfile: boolean; showDomains: boolean;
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
    <nav aria-label={t("workspace")}>{sections.map(([item, icon]) => button(item, icon))}{showDomains && button("domains", Network)}</nav>
    <div className="rail-bottom">
      {showProfile && button("profile", UserRound)}
      {button("settings", Settings2)}
    </div>
  </aside>;
}
