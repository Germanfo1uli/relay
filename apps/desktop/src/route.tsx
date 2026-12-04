import { Globe2, RadioTower, Terminal } from "lucide-react";
import type { Language, Phase } from "./api";
import { design } from "./design";
import { getHost } from "./views";

export function Route({ lang, phase, port, gateway, url, illustrated = false, vertical = false }:
  { lang: Language; phase: Phase | "example" | "verified"; port?: number; gateway?: string; url?: string | null; illustrated?: boolean; vertical?: boolean }) {
  const d = design(lang);
  const nodes = [
    { icon: Terminal, label: d.origin, value: port ? `localhost:${port}` : "" },
    { icon: RadioTower, label: "Relay Gateway", value: gateway ? getHost(gateway) : "" },
    { icon: Globe2, label: d.endpoint, value: url ? getHost(url) : illustrated ? "" : d.pendingUrl },
  ];
  return <div className={`network-route ${phase} ${illustrated ? "illustrated" : ""} ${vertical ? "vertical" : ""}`} aria-label={d.route}>
    {nodes.map(({ icon: Icon, label, value }, i) => <div className="network-node" key={label}>
      {!!i && <div className="network-wire" aria-hidden><span/></div>}
      <div className={`network-symbol node-${i}`}><Icon size={illustrated ? 24 : 15} strokeWidth={1.55}/></div>
      <div className="node-copy"><strong>{label}</strong>{value && <small className={`mono ${!url && i === 2 ? "unassigned" : ""}`} title={value}>{value}</small>}</div>
    </div>)}
  </div>;
}
