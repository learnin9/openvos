import { ChevronLeft, ChevronRight, Inbox, Search } from "lucide-react";
import { Fragment, ReactNode, useState } from "react";
import { Access, AccessSection, Binding, Rate, Trunk, TrunkOptionsStatus, titles, groupLabel } from "../lib/access";
import type { EditItem } from "./editor";

type Props = {
  section: AccessSection; data: Access; pending: boolean;
  recharge: (id: string) => void;
  groupId?: string;
  editRate: (rate: Rate) => void;
  bind: (target: Binding) => void;
  change: (id: string, body: object) => void;
  edit: (item: EditItem) => void;
  trunkOptions?: TrunkOptionsStatus | null;
};
type Row = { id: string; values: string[]; enabled: boolean; controls: ReactNode; more?: ReactNode };
const headings = {
  accounts: ["账户编码", "账户名称", "余额（元）", "欠费额度（元）", "付费模式", "话机数", "客户中继数", "销售费率组", "联系信息"],
  extensions: ["话机号码", "SIP 域名", "所属账户", "注册状态", "并发上限"],
  trunks: ["中继编码", "角色", "所属账户", "对端地址", "OPTIONS 状态", "并发上限", "费率组", "结算账户"],
  carrierAccounts: ["运营商名称", "结算账号", "默认成本费率组", "落地中继数"],
  inbound: ["完整 DID", "来源运营商", "所属账户", "呼入目标"],
  outbound: ["号码前缀", "优先级", "所属账户", "出口运营商"],
  rates: ["被叫前缀", "主叫前缀", "首段（秒）", "首段费用（元）", "续段（秒）", "续段费用（元）"],
};
const pageSize = 10;
const callLimit = (maxCalls: number) => maxCalls ? `${maxCalls} 路` : "不限";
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

function rowsFor({ section, data, pending, change, edit, trunkOptions, groupId, editRate, bind, recharge }: Props): Row[] {
  const groups = new Map(data.rateGroups.map(g => [g.id, groupLabel(g)]));
  const defaults = new Map(data.accounts.map(a => [a.id, groups.get(a.rateGroupId ?? "")]));
  const carrierAccounts = new Map(data.carrierAccounts.map(a => [a.id, a]));
  function binding(target: Binding) {
    return <button type="button" disabled={pending} className="row-edit" aria-label={"绑定费率 " + target.code}
      onClick={() => bind(target)}>绑定费率</button>;
  }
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
  function editable(record: Row, label: string, onClick: () => void): Row {
    return { ...record, controls: <div className="directions">
      {record.controls}
      <button type="button" className="row-edit" disabled={pending} aria-label={label} onClick={onClick}>编辑</button>
    </div> };
  }
  switch (section) {
    case "accounts": {
      const phones = new Map<string, number>(), gateways = new Map<string, number>();
      for (const e of data.extensions) phones.set(e.accountId, (phones.get(e.accountId) || 0) + 1);
      for (const t of data.trunks) if (t.accountId) gateways.set(t.accountId, (gateways.get(t.accountId) || 0) + 1);
      return data.accounts.map(a => {
        const record = row(a, a.code, a.name, a.balance, a.creditLimit, a.billingMode === "prepaid" ? "预付费" : "后付费",
          String(phones.get(a.id) || 0), String(gateways.get(a.id) || 0), defaults.get(a.id) ?? "未绑定",
          [a.company, a.email, a.mobile].filter(Boolean).join("\n") || "—");
        return { ...record, controls: <>{record.controls}
          <button type="button" className="row-edit" disabled={pending} aria-label={"编辑账户 " + a.code}
            onClick={() => edit({ mode: "accounts", accountProfile: a })}>编辑</button>
          <button type="button" className="row-edit" disabled={pending} aria-label={"调整欠费额度 " + a.code}
            onClick={() => edit({ mode: "accounts", creditAccount: a })}>额度</button>
          <button className="row-edit" disabled={pending} aria-label={"充值 " + a.code} onClick={() => recharge(a.id)}>充值</button>
        </>, more: binding({ ...a, kind: "account" }) };
      });
    }
    case "extensions":
      return data.extensions.map(e => {
        const record = row(e, e.username, e.domain, accounts.get(e.accountId)!, e.online ? "在线" : "离线", callLimit(e.maxCalls));
        return editable(record, `编辑话机 ${e.username}@${e.domain}`, () => edit({ mode: "extensions", extension: e }));
      });
    case "trunks":
      return data.trunks.map(t => {
        const source = address(t.sourceIp, t.sourcePort, t.sourceProto);
        const gateway = address(t.gatewayIp, t.gatewayPort, t.gatewayProto);
        const carrierAccount = carrierAccounts.get(t.carrierAccountId ?? "");
        const inherited = t.kind === "carrier" ? groups.get(carrierAccount?.rateGroupId ?? "") : defaults.get(t.accountId ?? "");
        return {
          id: t.id, enabled: t.allowReceive || t.allowSend,
          values: [t.code, t.kind === "customer" ? "客户" : "运营商", accounts.get(t.accountId || "") || "—",
            source === gateway ? gateway : `来话 ${source}\n出话 ${gateway}`, optionsLabel(t, trunkOptions), callLimit(t.maxCalls),
            groups.get(t.rateGroupId ?? "") ?? (inherited ? "继承 · " + inherited : "未绑定"),
            carrierAccount ? carrierAccount.name + " · " + carrierAccount.number : t.kind === "carrier" ? "未绑定" : "—"],
          controls: <>
            {toggle(t.id, "allowReceive", t.allowReceive, "接收")}
            {toggle(t.id, "allowSend", t.allowSend, "送话")}
            <button type="button" className="row-edit" disabled={pending}
              aria-label={`编辑中继 ${t.code}`} onClick={() => edit({ mode: "trunks", trunk: t })}>编辑</button>
          </>,
          more: <>
            {binding(t)}
            {t.kind === "carrier" && <button type="button" className="row-edit" disabled={pending}
              aria-label={`绑定结算账户 ${t.code}`} onClick={() => edit({ mode: "carrierBinding", trunk: t })}>绑定结算账户</button>}
          </>,
        };
      });
    case "carrierAccounts": {
      const counts = new Map<string, number>();
      for (const trunk of data.trunks) {
        if (trunk.carrierAccountId) counts.set(trunk.carrierAccountId, (counts.get(trunk.carrierAccountId) ?? 0) + 1);
      }
      return data.carrierAccounts.map(a => editable({
        id: a.id, enabled: true, controls: null,
        values: [a.name, a.number, groups.get(a.rateGroupId ?? "") ?? "未设置", String(counts.get(a.id) ?? 0)],
      }, `编辑结算账户 ${a.name} ${a.number}`, () => edit({ mode: "carrierAccounts", carrierAccount: a })));
    }
    case "inbound":
      return data.inbound.map(r => {
        const source = trunks.get(r.sourceTrunkId)!;
        const record = row(r, r.did, source, accounts.get(r.accountId)!,
          r.extensionId ? extensions.get(r.extensionId)! : trunks.get(r.targetTrunkId!)!);
        return editable(record, `编辑呼入路由 ${r.did} · ${source}`, () => edit({ mode: "inbound", inbound: r }));
      });
    case "outbound":
      return data.outbound.map(r => {
        const account = accounts.get(r.accountId)!;
        const record = row(r, r.prefix, String(r.priority), account, trunks.get(r.targetTrunkId)!);
        return editable(record, `编辑呼出路由 ${r.prefix} · ${account} · 优先级 ${r.priority}`, () => edit({ mode: "outbound", outbound: r }));
      });
    case "rates":
      return data.rates.filter(r => r.groupId === groupId).map(r => {
        const record = row(r, r.calledPrefix || "不限", r.callerPrefix || "不限", String(r.firstSeconds), r.firstPrice, String(r.nextSeconds), r.nextPrice);
        return editable(record, "编辑费率", () => editRate(r));
      });
  }
}

function columnClass(section: AccessSection, title: string) {
  if (title === "联系信息" || title === "结算账户") return "detail-only";
  if (["话机数", "客户中继数", "销售费率组", "费率组"].includes(title)) return "secondary-column";
  if (section === "trunks" && title === "所属账户") return "trunk-account";
  if (title === "付费模式") return "billing-mode";
}

function cell(title: string, text: string) {
  if (title === "注册状态") return <span className={text === "在线" ? "online" : "offline"}>{text}</span>;
  if (title === "余额（元）" && text.startsWith("-")) return <span className="debt">{text}</span>;
  if (title === "对端地址") return <span className="record-lines">{text}</span>;
  if (title === "OPTIONS 状态" && text !== "—") {
    return <span className={text === "双向正常" ? "online" : text === "主动探测失败" ? "offline probe-failed" : "offline"}>{text}</span>;
  }
  return text;
}

export function Records(props: Props) {
  const { section } = props;
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("");
  const [page, setPage] = useState(1);
  const [expanded, setExpanded] = useState("");
  const rows = rowsFor(props).filter(row =>
    (!filter || String(row.enabled) === filter) &&
    row.values.join(" ").toLowerCase().includes(search.trim().toLowerCase()));
  const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  const current = Math.min(pages, page);
  const controlsHeading = "操作";
  const columns = headings[section].map((title, i) => ({ title, i, className: columnClass(section, title) }));
  const mainColumns = columns.filter(c => c.className !== "detail-only");
  return <section className="records">
    <div className="tools">
      <label className="search"><Search size={17} />
        <input type="search" aria-label="搜索记录" placeholder={section === "rates" ? "搜索前缀或费用…" : "搜索" + titles[section] + "…"}
          value={search} onChange={e => { setSearch(e.target.value); setPage(1); }} />
      </label>
      {section !== "carrierAccounts" && <select aria-label="筛选状态" value={filter} onChange={e => { setFilter(e.target.value); setPage(1); }}>
        <option value="">全部状态</option>
        <option value="true">{section === "trunks" ? "有方向开启" : "已启用"}</option>
        <option value="false">{section === "trunks" ? "双向关闭" : "已停用"}</option>
      </select>}
    </div>
    <div className="scroll">
      <table className={"access-list " + section} aria-label={titles[section] + "列表"}>
        <thead><tr>{mainColumns.map(({ title, className }) => <th key={title} className={className} data-label={title}>{title}</th>)}<th>{controlsHeading}</th></tr></thead>
        <tbody>{rows.slice((current - 1) * pageSize, current * pageSize).map(row =>
          <Fragment key={row.id}>
            <tr>
              {mainColumns.map(({ title, i, className }) => <td key={title} className={className} data-label={title}>{cell(title, row.values[i])}</td>)}
              <td data-label={controlsHeading}>{row.more ? <div className="directions">
                {row.controls}
                <button className="row-edit" aria-label={"更多操作 " + row.values[0]} aria-expanded={expanded === row.id}
                  onClick={() => setExpanded(expanded === row.id ? "" : row.id)}>{expanded === row.id ? "收起" : "更多"}</button>
              </div> : row.controls}</td>
            </tr>
            {row.more && expanded === row.id && <tr className="details-row"><td colSpan={mainColumns.length + 1}>
              <div className="record-extra">
                <dl className="call-details">
                  {columns.map(({ title, i, className }) => className && <div key={title} className={className}>
                    <dt>{title}</dt><dd className="record-lines">{row.values[i]}</dd>
                  </div>)}
                </dl>
                <div className="actions">{row.more}</div>
              </div>
            </td></tr>}
          </Fragment>)}</tbody>
      </table>
    </div>
    {!rows.length && <div className="empty"><Inbox size={38} strokeWidth={1.4} />
      {search || filter ? "没有符合条件的记录" : "暂无" + (section === "rates" ? "费率" : titles[section]) + "，可通过右上方按钮新增"}
    </div>}
    <footer><span>共 {rows.length} 条记录</span>
      <button disabled={current === 1} aria-label="上一页" onClick={() => setPage(current - 1)}><ChevronLeft size={17} /></button>
      {current} / {pages}
      <button disabled={current === pages} aria-label="下一页" onClick={() => setPage(current + 1)}><ChevronRight size={17} /></button>
    </footer>
  </section>;
}
