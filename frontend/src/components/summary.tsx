import { UsersRound, PhoneCall, Network, Waypoints } from "lucide-react";
import { Access, AccessSection } from "../lib/access";

export function Summary({ data, loaded, section }: { data: Access; loaded: boolean; section: AccessSection }) {
  const { accounts, extensions, trunks, inbound, outbound } = data;
  const stats = [
    { label: "启用账户", icon: UsersRound, n: accounts.filter(a => a.enabled).length, total: accounts.length },
    { label: "在线话机", icon: PhoneCall, n: extensions.filter(e => e.online).length, total: extensions.length },
    { label: "运营商中继", icon: Network, n: trunks.filter(t => t.kind === "carrier").length, total: trunks.length },
    { label: "启用路由", icon: Waypoints, n: [...inbound, ...outbound].filter(r => r.enabled).length, total: inbound.length + outbound.length },
  ];
  const current = section === "accounts" ? 0 : section === "extensions" ? 1 : section === "trunks" ? 2 : 3;
  return <section className="stats" aria-label="接入概况">
    {stats.map(({ icon: Icon, label, n, total }, i) => <div key={label} className={i === current ? "current" : undefined}>
      <span className="tile"><Icon size={21} /></span>
      <div>{label}<strong>{loaded ? n : "—"}<small> / {loaded ? total : "—"}</small></strong></div>
    </div>)}
  </section>;
}
