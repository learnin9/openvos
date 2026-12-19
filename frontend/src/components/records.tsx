import { ChevronLeft, ChevronRight, Inbox, Search } from "lucide-react";
import { ReactNode, useState } from "react";
import { Access, Extension, Section, Trunk, TrunkOptionsStatus, titles } from "../lib/access";

type Props = {
  section: Section; data: Access; pending: boolean;
  change: (id: string, body: object) => void;
  editExtension: (extension: Extension) => void;
  editTrunk: (trunk: Trunk) => void;
  trunkOptions?: TrunkOptionsStatus | null;
};
type Row = { id: string; values: string[]; enabled: boolean; controls: ReactNode };
const headings = {
  accounts: ["账户编码", "账户名称", "付费模式", "话机数", "客户中继数"],
  extensions: ["话机号码", "SIP 域名", "所属账户", "注册状态"],
  trunks: ["中继编码", "角色", "所属账户", "对端地址", "OPTIONS 状态"],
  inbound: ["完整 DID", "来源运营商", "所属账户", "呼入目标"],
  outbound: ["号码前缀", "优先级", "所属账户", "出口运营商"],
};
const pageSize = 10;
const address = (ip: string, port: number, proto: string) =>
  (ip.includes(":") ? "[" + ip + "]" : ip) + ":" + port + " / " + proto.toUpperCase();

function optionsLabel(trunk: Trunk, statuses: Props["trunkOptions"]) {
  if (trunk.kind !== "carrier") return "—";
  if (!trunk.allowReceive && !trunk.allowSend) return "已停用";
  if (statuses === null) return "状态不可用";
  const status = statuses?.[trunk.id];
  if (!trunk.allowSend) return status?.inbound === "ok" ? "应答正常" : "待对端探测";
  if (status?.outbound === "failed") return "主动探测失败";
  if (status?.outbound === "ok") return status.inbound === "ok" ? "双向正常" : "仅主动探测正常";
  return status?.inbound === "ok" ? "仅应答正常" : "待探测";
}

function rowsFor({ section, data, pending, change, editExtension, editTrunk, trunkOptions }: Props): Row[] {
  const accounts = new Map(data.accounts.map(a => [a.id, a.name + " · " + a.code]));
  const trunks = new Map(data.trunks.map(t => [t.id, t.code]));
  const extensions = new Map(data.extensions.map(e => [e.id, e.username + "@" + e.domain]));
  function toggle(id: string, key: string, active: boolean, label: string) {
    return <button type="button" role="switch" aria-checked={active} disabled={pending}
      onClick={() => change(id, { [key]: !active })} className="toggle">
      <span />{label}
    </button>;
  }
  function row(item: { id: string; enabled: boolean }, ...values: string[]): Row {
    return { ...item, values, controls: toggle(item.id, "enabled", item.enabled, item.enabled ? "启用" : "停用") };
  }
  switch (section) {
    case "accounts": {
      const phones = new Map<string, number>(), gateways = new Map<string, number>();
      for (const e of data.extensions) phones.set(e.accountId, (phones.get(e.accountId) || 0) + 1);
      for (const t of data.trunks) if (t.accountId) gateways.set(t.accountId, (gateways.get(t.accountId) || 0) + 1);
      return data.accounts.map(a => row(a, a.code, a.name, a.billingMode === "prepaid" ? "预付费" : "后付费",
        String(phones.get(a.id) || 0), String(gateways.get(a.id) || 0)));
    }
    case "extensions":
      return data.extensions.map(e => {
        const record = row(e, e.username, e.domain, accounts.get(e.accountId)!, e.online ? "在线" : "离线");
        return { ...record, controls: <div className="directions">
          {record.controls}
          <button type="button" className="row-edit" disabled={pending}
            aria-label={`编辑话机 ${e.username}@${e.domain}`} onClick={() => editExtension(e)}>编辑</button>
        </div> };
      });
    case "trunks":
      return data.trunks.map(t => {
        const source = address(t.sourceIp, t.sourcePort, t.sourceProto);
        const gateway = address(t.gatewayIp, t.gatewayPort, t.gatewayProto);
        return {
          id: t.id, enabled: t.allowReceive || t.allowSend,
          values: [t.code, t.kind === "customer" ? "客户" : "运营商", accounts.get(t.accountId || "") || "—",
            source === gateway ? gateway : `来话 ${source}\n出话 ${gateway}`, optionsLabel(t, trunkOptions)],
          controls: <div className="directions">
            {toggle(t.id, "allowReceive", t.allowReceive, "接收")}
            {toggle(t.id, "allowSend", t.allowSend, "送话")}
            <button type="button" className="row-edit" disabled={pending}
              aria-label={`编辑中继 ${t.code}`} onClick={() => editTrunk(t)}>编辑</button>
          </div>,
        };
      });
    case "inbound":
      return data.inbound.map(r => row(r, r.did, trunks.get(r.sourceTrunkId)!, accounts.get(r.accountId)!,
        r.extensionId ? extensions.get(r.extensionId)! : trunks.get(r.targetTrunkId!)!));
    case "outbound":
      return data.outbound.map(r => row(r, r.prefix, String(r.priority), accounts.get(r.accountId)!, trunks.get(r.targetTrunkId)!));
  }
}

export function Records(props: Props) {
  const { section } = props;
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("");
  const [page, setPage] = useState(1);
  const rows = rowsFor(props).filter(row =>
    (!filter || String(row.enabled) === filter) &&
    row.values.join(" ").toLowerCase().includes(search.trim().toLowerCase()));
  const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  const current = Math.min(pages, page);
  const controlsHeading = section === "trunks" ? "操作" : "配置状态";
  return <section className="records">
    <div className="tools">
      <label className="search"><Search size={17} />
        <input type="search" aria-label="搜索记录" placeholder={"搜索" + titles[section] + "…"}
          value={search} onChange={e => { setSearch(e.target.value); setPage(1); }} />
      </label>
      <select aria-label="筛选状态" value={filter} onChange={e => { setFilter(e.target.value); setPage(1); }}>
        <option value="">全部状态</option>
        <option value="true">{section === "trunks" ? "有方向开启" : "已启用"}</option>
        <option value="false">{section === "trunks" ? "双向关闭" : "已停用"}</option>
      </select>
    </div>
    <div className="scroll">
      <table aria-label={titles[section] + "列表"}>
        <thead><tr>{headings[section].map(title => <th key={title}>{title}</th>)}<th>{controlsHeading}</th></tr></thead>
        <tbody>{rows.slice((current - 1) * pageSize, current * pageSize).map(row =>
          <tr key={row.id}>{row.values.map((text, i) => <td key={i} data-label={headings[section][i]}>
            {section === "extensions" && i === 3 ? <span className={text === "在线" ? "online" : "offline"}>{text}</span> :
              section === "trunks" && i === 3 ? <span className="trunk-address">{text}</span> :
              section === "trunks" && i === 4 && text !== "—" ?
                <span className={text === "双向正常" ? "online" : text === "主动探测失败" ? "offline probe-failed" : "offline"}>{text}</span> : text}
          </td>)}<td data-label={controlsHeading}>{row.controls}</td></tr>)}</tbody>
      </table>
    </div>
    {!rows.length && <div className="empty"><Inbox size={38} strokeWidth={1.4} />
      {search || filter ? "没有符合条件的记录" : "暂无" + titles[section] + "，可通过右上方按钮新增"}
    </div>}
    <footer><span>共 {rows.length} 条记录</span>
      <button disabled={current === 1} aria-label="上一页" onClick={() => setPage(current - 1)}><ChevronLeft size={17} /></button>
      {current} / {pages}
      <button disabled={current === pages} aria-label="下一页" onClick={() => setPage(current + 1)}><ChevronRight size={17} /></button>
    </footer>
  </section>;
}
