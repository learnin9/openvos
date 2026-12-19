import { UsersRound, PhoneCall, Network, Waypoints } from "lucide-react";
import { Access } from "../lib/access";

export function Summary({ data, loaded }: { data: Access; loaded: boolean }) {
  const { accounts, extensions, trunks, inbound, outbound } = data;
  const stats = [
    { label: "启用账户", icon: UsersRound, n: accounts.filter(a => a.enabled).length, total: accounts.length },
    { label: "在线话机", icon: PhoneCall, n: extensions.filter(e => e.online).length, total: extensions.length },
    { label: "运营商中继", icon: Network, n: trunks.filter(t => t.kind === "carrier").length, total: trunks.length },
    { label: "启用路由", icon: Waypoints, n: [...inbound, ...outbound].filter(r => r.enabled).length, total: inbound.length + outbound.length },
  ];
  return <section className="stats" aria-label="接入概况">
    {stats.map(({ icon: Icon, label, n, total }) => <div key={label}>
      <span className="tile"><Icon size={21} /></span>
      <div>{label}<strong>{loaded ? n : "—"}<small> / {loaded ? total : "—"}</small></strong></div>
    </div>)}
  </section>;
}
