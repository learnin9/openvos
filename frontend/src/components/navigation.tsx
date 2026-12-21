import { Activity, ArrowLeftRight, Settings, UsersRound, Phone, Network, PhoneIncoming, PhoneOutgoing, Server, X, Tags, History, Wallet, Building2, ClipboardList, SquareTerminal } from "lucide-react";
import { Section, sectionTitle } from "../lib/access";
import { useEffect, useRef } from "react";

const icons = { accounts: UsersRound, extensions: Phone, trunks: Network, inbound: PhoneIncoming, outbound: PhoneOutgoing, mappings: ArrowLeftRight, rates: Tags, carrierAccounts: Building2, calls: History, recharges: Wallet, callMonitor: Activity, sngrep: SquareTerminal, auditLogs: ClipboardList, settings: Settings };

export function Navigation({ section, open, close }: { section: Section; open: boolean; close: () => void }) {
  const dismiss = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (open) dismiss.current?.focus();
  }, [open]);
  return <>
    {open && <div className="shade" aria-hidden onClick={close} />}
    <aside id="navigation" className={open ? "open" : ""} role={open ? "dialog" : undefined}
      aria-modal={open || undefined} aria-label="导航菜单" onKeyDown={event => {
        if (open && event.key === "Escape") close();
      }}>
      <div className="brand"><img className="brand-mark" src="/openvos-badge.svg" alt="" width="44" height="44" />OpenVOS
        <button ref={dismiss} aria-label="关闭菜单" onClick={close} className="mobile"><X /></button>
      </div>
      <nav aria-label="业务导航">
        {(Object.keys(icons) as Section[]).map(key => {
          const Icon = icons[key];
          return <div key={key}>
            {key === "accounts" && <h2>接入管理</h2>}
            {key === "inbound" && <h2>路由管理</h2>}
            {key === "rates" && <h2>计费管理</h2>}
            {key === "callMonitor" && <h2>系统运维</h2>}
            <a href={"#" + key} aria-current={key === section ? "page" : undefined} onClick={close}>
              <Icon size={18} />{sectionTitle(key)}
            </a>
          </div>;
        })}
      </nav>
      <div className="node"><Server size={18} /> 单机管理端</div>
    </aside>
  </>;
}
