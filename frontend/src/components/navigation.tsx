import { Activity, ArrowLeftRight, Settings, UsersRound, Phone, Network, PhoneIncoming, PhoneOutgoing, Server, X,
  Tags, History, Wallet, Building2, ClipboardList, SquareTerminal, ChartNoAxesCombined, ChartColumn, ChartPie,
  Coins, TriangleAlert, ChevronDown, Waypoints, RadioTower, Wrench, BookOpen, CalendarClock, LayoutDashboard } from "lucide-react";
import { Section, sectionTitle, reportTitles } from "../lib/access";
import { useEffect, useRef, useState } from "react";
import release from "../../../version.json";

const icons = { dashboard: LayoutDashboard, accounts: UsersRound, extensions: Phone, trunks: Network, inbound: PhoneIncoming, outbound: PhoneOutgoing, mappings: ArrowLeftRight, rates: Tags, carrierAccounts: Building2, calls: History, recharges: Wallet, callMonitor: Activity, sngrep: SquareTerminal, auditLogs: ClipboardList, settings: Settings,
  traffic: ChartNoAxesCombined, customerReport: UsersRound, carrierReport: ChartPie, finance: Coins, failures: TriangleAlert, reportManagement: CalendarClock };

const groups: { name: string; icon: typeof Network; links: Section[] }[] = [
  { name: "接入管理", icon: RadioTower, links: ["accounts", "extensions", "trunks"] },
  { name: "路由管理", icon: Waypoints, links: ["inbound", "outbound", "mappings"] },
  { name: "计费管理", icon: BookOpen, links: ["rates", "carrierAccounts", "calls", "recharges"] },
  { name: "呼叫报表", icon: ChartColumn, links: Object.keys(reportTitles) as Section[] },
  { name: "系统运维", icon: Wrench, links: ["callMonitor", "sngrep", "auditLogs", "settings"] },
];

const directoryQuery = "(min-width: 851px) and (min-height: 1024px), (min-width: 1600px) and (min-height: 900px)";

export function navigationGroup(section: Exclude<Section,"dashboard">) {
  return groups.find(group => group.links.includes(section))!;
}

export function Navigation({ section, open, close }: { section: Section; open: boolean; close: () => void }) {
  const dismiss = useRef<HTMLButtonElement>(null);
  const active = section === "dashboard" ? undefined : navigationGroup(section);
  const [wide, setWide] = useState(() => window.matchMedia(directoryQuery).matches);
  const [expanded, setExpanded] = useState<string[]>(() => wide ? groups.map(g => g.name) : []);
  useEffect(() => {
    const desktop = window.matchMedia(directoryQuery);
    const adapt = () => {
      setWide(desktop.matches);
      setExpanded(desktop.matches ? groups.map(g => g.name) : []);
    };
    desktop.addEventListener("change", adapt);
    return () => desktop.removeEventListener("change", adapt);
  }, []);
  useEffect(() => {
    if (active) setExpanded(current => wide ? Array.from(new Set([...current, active.name])) : [active.name]);
  }, [active, section, wide]);
  useEffect(() => {
    if (open) dismiss.current?.focus();
  }, [open]);
  return <>
    {open && <div className="shade" aria-hidden onClick={close} />}
    <aside id="navigation" className={open ? "open" : wide ? "nav-directory" : ""} role={open ? "dialog" : undefined}
      aria-modal={open || undefined} aria-label="导航菜单" onKeyDown={event => {
        if (open && event.key === "Escape" && !event.nativeEvent.isComposing) close();
      }}>
      <div className="brand">
        <img className="brand-mark" src="/openvos-badge.svg" alt="" width="44" height="44" />
        <div className="brand-name">
          <span className="brand-wordmark">OpenVOS</span>
          <small className="brand-version" title={release.version}>{release.version}</small>
        </div>
        <button ref={dismiss} aria-label="关闭菜单" onClick={close} className="mobile"><X /></button>
      </div>
      <nav aria-label="业务导航">
        <a href="#dashboard" className="overview-link" aria-current={section === "dashboard" ? "page" : undefined} onClick={close}>
          <LayoutDashboard size={18} />运营总览
        </a>
        {groups.map(group => {
          const shown = expanded.includes(group.name);
          const id = "nav-" + group.links[0];
          return <div key={id}>
            <h2><button type="button" aria-controls={id} aria-expanded={shown} className={group === active ? "current" : ""}
              onClick={() => setExpanded(shown ? expanded.filter(name => name !== group.name) : wide ? [...expanded, group.name] : [group.name])}>
              {!wide && <group.icon size={18} />}{group.name}<ChevronDown size={16} />
            </button></h2>
            <div id={id} hidden={!shown}>
              {group.links.map(key => {
                const Icon = icons[key];
                return <a key={key} href={"#" + key} aria-current={key === section ? "page" : undefined} onClick={close}>
                  <Icon size={16} />{sectionTitle(key)}
                </a>;
              })}
            </div>
          </div>;
        })}
      </nav>
      <div className="node"><Server size={18} /> 单机管理端</div>
    </aside>
  </>;
}
