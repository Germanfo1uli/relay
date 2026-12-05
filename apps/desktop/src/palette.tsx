import { shortcutModifier } from "./platform";
import { useState } from "react";
import { ArrowDown, ArrowRight, ArrowUp, ArrowUpRight, Command, Copy, FlaskConical, FolderClosed, Play, Plus, Search, Settings2, Square, Terminal } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { activePhase } from "./api";
import type { Language, Project, Service, Tunnel } from "./api";
import { design } from "./design";
import type { T } from "./i18n";

type Entry = { id: string; label: string; group: string; icon: LucideIcon; hint?: string; hotkey?: string; action: () => void };

export function Palette({ t, lang, demo, configured, tunnels, services, projects, onSettings, onCreate, onDemo, onShowServices, onStart, onStop, onCopy, onOpen, onProject }:
  { t: T; lang: Language; demo: boolean; configured: boolean; tunnels: Tunnel[]; services: Service[]; projects: Project[];
    onSettings: () => void; onCreate: () => void; onDemo: () => void; onShowServices: () => void;
    onStart: (item: Tunnel) => void; onStop: (item: Tunnel) => void; onCopy: (item: Tunnel) => void;
    onOpen: (port: number) => void; onProject: (id: number) => void }) {
  const d = design(lang);
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState(0);
  const needle = query.trim().toLocaleLowerCase(lang);
  const commands: Entry[] = [
    ...(configured && !demo ? [{ id: "create", label: t("newTunnel"), group: d.commandsGroup, icon: Plus, action: onCreate, hotkey: `${shortcutModifier} N` }] : []),
    { id: "settings", label: t("openSettings"), group: d.commandsGroup, icon: Settings2, action: onSettings },
    { id: "services", label: t("services"), group: d.commandsGroup, icon: Terminal, action: onShowServices },
    { id: "demo", label: t(demo ? "exitDemo" : "exploreDemo"), group: d.commandsGroup, icon: FlaskConical, action: onDemo },
  ];
  if (!demo) {
    for (const tunnel of tunnels) {
      const active = activePhase(tunnel.status.phase);
      if (tunnel.status.phase !== "stopping") commands.push({
        id: `run-${tunnel.id}`, label: t(active ? "stop" : "start"), hint: tunnel.label, group: d.tunnelGroup,
        icon: active ? Square : Play, action: () => active ? onStop(tunnel) : onStart(tunnel),
      });
      if (tunnel.status.publicUrl) commands.push({
        id: `copy-${tunnel.id}`, label: t("copy"), hint: tunnel.label, group: d.tunnelGroup, icon: Copy, action: () => onCopy(tunnel),
      });
    }
    for (const service of services) commands.push({
      id: `service-${service.port}`, label: d.browseLocal, hint: `localhost:${service.port} · ${service.framework ?? service.process}`,
      group: d.serviceGroup, icon: ArrowUpRight, action: () => onOpen(service.port),
    });
  }
  for (const project of projects) commands.push({
    id: `project-${project.id}`, label: project.name, group: d.projectGroup, icon: FolderClosed, action: () => onProject(project.id),
  });
  const entries = commands.filter((entry) => `${entry.group} ${entry.label} ${entry.hint ?? ""}`.toLocaleLowerCase(lang).includes(needle));
  return <div className="palette">
    <label className="palette-input"><Search size={20}/><input aria-label={t("commands")} placeholder={t("commands")} value={query} role="combobox"
      aria-expanded="true" aria-controls="relay-command-results" aria-activedescendant={entries[selected] ? `command-${entries[selected].id}` : undefined}
      onChange={(event) => { setQuery(event.target.value); setSelected(0); }}
      onKeyDown={(event) => {
        if (event.key === "ArrowDown" || event.key === "ArrowUp") {
          event.preventDefault();
          setSelected((old) => {
            const next = entries.length ? (old + (event.key === "ArrowDown" ? 1 : entries.length - 1)) % entries.length : 0;
            document.getElementById(`command-${entries[next]?.id}`)?.scrollIntoView({ block: "nearest" });
            return next;
          });
        } else if (event.key === "Enter") { event.preventDefault(); entries[selected]?.action(); }
      }}/><kbd>esc</kbd></label>
    <div className="palette-results" id="relay-command-results" role="listbox" aria-label={t("commands")}>
      {entries.map(({ id, label, icon: Icon, action, group, hint, hotkey }, index) => <div key={id}>
        {(index === 0 || entries[index - 1]?.group !== group) && <div className="palette-group">{group}</div>}
        <button id={`command-${id}`} role="option" aria-selected={index === selected} tabIndex={-1}
          className={index === selected ? "selected" : ""} onClick={action} onMouseEnter={() => setSelected(index)}>
          <span className="command-tile"><Icon size={15}/></span><strong>{label}</strong>{hint && <small>{hint}</small>}
          {hotkey ? <kbd>{hotkey}</kbd> : <ArrowRight size={14}/>}
        </button>
      </div>)}
      {!entries.length && <div className="quiet">{t("noMatches")}</div>}
    </div>
    <footer><span><Command size={13}/> Relay</span><span><ArrowUp size={12}/><ArrowDown size={12}/><kbd>↵</kbd></span></footer>
  </div>;
}
