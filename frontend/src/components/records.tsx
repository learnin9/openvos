import { Inbox, Search } from "lucide-react";
import { ReactNode, useId, useRef, useState } from "react";
import { Access, AccessSection, Account, Binding, Rate, Trunk, TrunkOptionsStatus, titles, groupLabel } from "../lib/access";
import { AmountComparison, amountInMicros, matchesAmount, normalizeIP } from "../lib/record-filters";
import type { EditItem } from "./editor";
import type { RemovalTarget } from "./removal-dialog";
import { PageControls, PageSizeSelect, defaultPageSize } from "./pagination";
import { RecordScroll } from "./record-scroll";

type Props = {
  section: AccessSection; data: Access; pending: boolean;
  recharge: (id: string) => void;
  groupId?: string;
  editRate: (rate: Rate) => void;
  bind: (target: Binding) => void;
  change: (id: string, body: object) => void;
  edit: (item: EditItem) => void;
  remove: (target: RemovalTarget) => void;
  related: string | null;
  trunkOptions?: TrunkOptionsStatus | null;
};
type Row = { id: string; values: string[]; enabled: boolean; controls: ReactNode; balanceHold?: boolean };
const headings = {
  mappings: ["客户中继", "呼入主叫", "平台话机", "所属账户", "呼出被叫", "备注"],
  accounts: ["账户编码", "账户名称", "余额（元）", "欠费额度（元）", "付费模式", "话机数", "客户中继数", "销售费率组", "联系信息", "本期月最低消费（元）"],
  extensions: ["话机号码", "SIP 域名", "所属账户", "注册状态", "并发上限"],
  trunks: ["中继编码", "角色 / 接入", "所属账户", "对端地址", "中继状态", "最近注册 / 到期", "并发上限", "费率组", "结算账户"],
  carrierAccounts: ["运营商名称", "结算账号", "余额（元）", "欠费额度（元）", "付费模式", "余额校验", "告警阈值（元）", "默认成本费率组", "落地中继数"],
  inbound: ["完整 DID", "来源运营商", "所属账户", "呼入目标"],
  outbound: ["号码前缀", "优先级", "所属账户", "出口运营商"],
  rates: ["被叫前缀", "主叫前缀", "首段（秒）", "首段费用（元）", "续段（秒）", "续段费用（元）"],
};
const callLimit = (maxCalls: number) => maxCalls ? `${maxCalls} 路` : "不限";
const address = (ip: string, port: number, proto: string) =>
  (ip.includes(":") ? "[" + ip + "]" : ip) + ":" + port + " / " + proto.toUpperCase();

const registrationTime = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23",
});

function optionsLabel(trunk: Trunk, statuses: Props["trunkOptions"]) {
  if (trunk.accessMode === "dynamic") {
    if (!trunk.allowReceive && !trunk.allowSend) return "已停用";
    if (!statuses) return statuses === null ? "状态不可用" : "读取中";
    return statuses[trunk.id]?.registration ? "已注册" : "离线";
  }
  if (trunk.kind !== "carrier") return "—";
  if (!trunk.allowReceive && !trunk.allowSend) return "已停用";
  if (statuses === null) return "状态不可用";
  const status = statuses?.[trunk.id];
  if (!trunk.allowSend) return status?.inbound === "ok" ? "应答正常" : "待对端探测";
  if (status?.outbound === "failed") return "主动探测失败";
  if (status?.outbound === "ok") return status.inbound === "ok" ? "双向正常" : "仅主动探测正常";
  return status?.inbound === "ok" ? "仅应答正常" : "待探测";
}

function rowsFor({ section, data, pending, change, edit, trunkOptions, groupId, editRate, bind, recharge, remove }: Props): Row[] {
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
  function deletion(id: string, name: string) {
    if (section === "rates" || section === "carrierAccounts") return null;
    return <button type="button" className="row-edit row-delete" disabled={pending}
      aria-label={"删除" + name} onClick={() => remove({ section, id, action: "delete" })}>删除</button>;
  }
  function editable(record: Row, label: string, onClick: () => void): Row {
    return { ...record, controls: <div className="directions">
      {record.controls}
      <button type="button" className="row-edit" disabled={pending} aria-label={"编辑" + label} onClick={onClick}>编辑</button>
      {deletion(record.id, label)}
    </div> };
  }
  switch (section) {
    case "mappings":
      return data.mappings.map(m => {
        const record = row(m, trunks.get(m.customerId) ?? "—", m.caller,
          m.needsReview ? m.username : extensions.get(m.extensionId) ?? m.username,
          accounts.get(m.accountId) ?? "—", m.called, m.note || "—");
        if (m.needsReview) record.controls = <span className="offline">待核对</span>;
        return editable(record, "号码变换 " + m.caller, () => edit({ mode: "mappings", mapping: m }));
      });
    case "accounts": {
      const phones = new Map<string, number>(), gateways = new Map<string, number>();
      for (const e of data.extensions) phones.set(e.accountId, (phones.get(e.accountId) || 0) + 1);
      for (const t of data.trunks) if (t.accountId) gateways.set(t.accountId, (gateways.get(t.accountId) || 0) + 1);
      return data.accounts.map(a => {
        const record = row(a, a.code, a.name, a.balance, a.creditLimit, a.billingMode === "prepaid" ? "预付费" : "后付费",
          String(phones.get(a.id) || 0), String(gateways.get(a.id) || 0), defaults.get(a.id) ?? "未绑定",
          [a.company, a.email, a.mobile].filter(Boolean).join(" · ") || "—", a.monthlyMinimumDue ? a.monthlyMinimumActive : "—");
        const minimum = <button type="button" className="row-edit" disabled={pending} aria-label={"月最低消费 " + a.code}
          onClick={() => edit({ mode: "accounts", minimumAccount: a })}>月最低消费</button>;
        if (a.closed) return { ...record, controls: <div className="directions">
          <span className="offline">已注销</span>
          {minimum}
          <button type="button" className="row-edit" disabled={pending} aria-label={"恢复账户 " + a.code}
            onClick={() => remove({ section, id: a.id, action: "restore" })}>恢复</button>
        </div> };
        const balanceHold = Boolean(a.monthlyMinimumDue || a.monthlyMinimumHold) && Number(a.balance) <= 0;
        return { ...record, balanceHold, controls: <div className="directions">{record.controls}
          <button type="button" className="row-edit" disabled={pending} aria-label={"编辑账户 " + a.code}
            onClick={() => edit({ mode: "accounts", accountProfile: a })}>编辑</button>
          <button type="button" className="row-edit" disabled={pending} aria-label={"调整欠费额度 " + a.code}
            onClick={() => edit({ mode: "accounts", creditAccount: a })}>额度</button>
          {minimum}
          <button type="button" className="row-edit" disabled={pending} aria-label={"充值 " + a.code} onClick={() => recharge(a.id)}>充值</button>
          {binding({ ...a, kind: "account" })}
          {!a.enabled && <button type="button" className="row-edit" disabled={pending} aria-label={"注销账户 " + a.code}
            onClick={() => remove({ section, id: a.id, action: "close" })}>注销</button>}
          {deletion(a.id, "账户 " + a.code)}
        </div> };
      });
    }
    case "extensions":
      return data.extensions.map(e => {
        const record = row(e, e.username, e.domain, accounts.get(e.accountId)!, e.online ? "在线" : "离线", callLimit(e.maxCalls));
        return editable(record, `话机 ${e.username}@${e.domain}`, () => edit({ mode: "extensions", extension: e }));
      });
    case "trunks":
      return data.trunks.map(t => {
        const dynamic = t.accessMode === "dynamic";
        const reg = dynamic ? trunkOptions?.[t.id]?.registration : undefined;
        const current = reg ? address(reg.ip, reg.port, reg.proto) : "—";
        const source = dynamic ? current : address(t.sourceIp, t.sourcePort, t.sourceProto);
        const gateway = dynamic ? current : address(t.gatewayIp, t.gatewayPort, t.gatewayProto);
        const endpoint = dynamic ? current + "\n" + t.registerUser + "@" + t.registerDomain
          : source === gateway ? gateway : "来话 " + source + "\n出话 " + gateway;
        const times = reg ? registrationTime.format(reg.registeredAt * 1000) + "\n" + registrationTime.format(reg.expiresAt * 1000) : "—";
        const carrierAccount = carrierAccounts.get(t.carrierAccountId ?? "");
        const inherited = t.kind === "carrier" ? groups.get(carrierAccount?.rateGroupId ?? "") : defaults.get(t.accountId ?? "");
        return {
          id: t.id, enabled: t.allowReceive || t.allowSend,
          values: [t.code, (t.kind === "customer" ? "客户" : "运营商") + (dynamic ? "\n动态注册" : "\n固定 IP"),
            accounts.get(t.accountId || "") || "—", endpoint, optionsLabel(t, trunkOptions), times, callLimit(t.maxCalls),
            groups.get(t.rateGroupId ?? "") ?? (inherited ? "继承 · " + inherited : "未绑定"),
            carrierAccount ? carrierAccount.name + " · " + carrierAccount.number : t.kind === "carrier" ? "未绑定" : "—"],
          controls: <div className="directions">
            {toggle(t.id, "allowReceive", t.allowReceive, "接收")}
            {toggle(t.id, "allowSend", t.allowSend, "送话")}
            <button type="button" className="row-edit" disabled={pending}
              aria-label={`编辑中继 ${t.code}`} onClick={() => edit({ mode: "trunks", trunk: t })}>编辑</button>
            {binding(t)}
            {t.kind === "carrier" && <button type="button" className="row-edit" disabled={pending}
              aria-label={`绑定结算账户 ${t.code}`} onClick={() => edit({ mode: "carrierBinding", trunk: t })}>绑定结算账户</button>}
            {deletion(t.id, "中继 " + t.code)}
          </div>,
        };
      });
    case "carrierAccounts": {
      const counts = new Map<string, number>();
      for (const trunk of data.trunks) {
        if (trunk.carrierAccountId) counts.set(trunk.carrierAccountId, (counts.get(trunk.carrierAccountId) ?? 0) + 1);
      }
      return data.carrierAccounts.map(a => {
        const record = row(a, a.name, a.number, a.balance, a.creditLimit, a.billingMode === "prepaid" ? "预付费" : "后付费",
          a.checkBalance ? "开启" : "关闭", a.alertThreshold ?? "未设置", groups.get(a.rateGroupId ?? "") ?? "未设置", String(counts.get(a.id) ?? 0));
        const label = a.name + " · " + a.number;
        return { ...record, controls: <div className="directions">{record.controls}
          <button type="button" className="row-edit" disabled={pending} aria-label={"编辑结算账户 " + label}
            onClick={() => edit({ mode: "carrierAccounts", carrierAccount: a })}>编辑</button>
          <button type="button" className="row-edit" disabled={pending} aria-label={"调整欠费额度 " + label}
            onClick={() => edit({ mode: "carrierAccounts", creditAccount: a })}>额度</button>
          <button type="button" className="row-edit" disabled={pending} aria-label={"运营商充值 " + label}
            onClick={() => recharge(a.id)}>充值</button>
        </div> };
      });
    }
    case "inbound":
      return data.inbound.map(r => {
        const source = trunks.get(r.sourceTrunkId)!;
        const record = row(r, r.did, source, accounts.get(r.accountId)!,
          r.extensionId ? extensions.get(r.extensionId)! : trunks.get(r.targetTrunkId!)!);
        return editable(record, `呼入路由 ${r.did} · ${source}`, () => edit({ mode: "inbound", inbound: r }));
      });
    case "outbound":
      return data.outbound.map(r => {
        const account = accounts.get(r.accountId)!;
        const record = row(r, r.prefix, String(r.priority), account, trunks.get(r.targetTrunkId)!);
        return editable(record, `呼出路由 ${r.prefix} · ${account} · 优先级 ${r.priority}`, () => edit({ mode: "outbound", outbound: r }));
      });
    case "rates":
      return data.rates.filter(r => r.groupId === groupId).map(r => {
        const record = row(r, r.calledPrefix || "不限", r.callerPrefix || "不限", String(r.firstSeconds), r.firstPrice, String(r.nextSeconds), r.nextPrice);
        return editable(record, "费率", () => editRate(r));
      });
  }
}

function cell(title: string, text: string) {
  if (title === "注册状态") return <span className={text === "在线" ? "online" : "offline"}>{text}</span>;
  if (title === "余额（元）" && text.startsWith("-")) return <span className="debt">{text}</span>;
  if (title === "中继状态" && text !== "—") {
    return <span className={text === "双向正常" || text === "已注册" ? "online" : text === "主动探测失败" ? "offline probe-failed" : "offline"}>{text}</span>;
  }
  if (["对端地址", "角色 / 接入", "最近注册 / 到期"].includes(title) && text.includes("\n")) {
    const [primary, secondary] = text.split("\n");
    return <><span className="trunk-line">{primary}</span><small className="trunk-line">{secondary}</small></>;
  }
  return text;
}

function relatedRecords(data: Access, section: AccessSection, relation: string): Access {
  const [from, id] = relation.split("/");
  const account = from === "accounts" ? id : "";
  const trunk = from === "trunks" ? id : "";
  const phone = from === "extensions" ? id : "";
  switch (section) {
    case "extensions":
      return { ...data, extensions: data.extensions.filter(e => e.accountId === account) };
    case "trunks":
      return { ...data, trunks: data.trunks.filter(t => t.accountId === account) };
    case "inbound":
      return { ...data, inbound: data.inbound.filter(r => r.accountId === account || r.extensionId === phone ||
        r.sourceTrunkId === trunk || r.targetTrunkId === trunk) };
    case "outbound":
      return { ...data, outbound: data.outbound.filter(r => r.accountId === account || r.targetTrunkId === trunk) };
    case "mappings": {
      const phones = new Set(data.extensions.filter(e => e.accountId === account).map(e => e.id));
      const trunks = new Set(data.trunks.filter(t => t.accountId === account).map(t => t.id));
      return { ...data, mappings: data.mappings.filter(m => m.accountId === account || m.customerId === trunk ||
        m.extensionId === phone || phones.has(m.extensionId) || trunks.has(m.customerId)) };
    }
    default:
      return data;
  }
}

type AmountFilter = { comparison: AmountComparison; value: string };
const emptyAmountFilter: AmountFilter = { comparison: "gt", value: "" };

function AmountFilterInput({ label, filter, invalid, onChange }: {
  label: string; filter: AmountFilter; invalid: boolean; onChange: (filter: AmountFilter) => void;
}) {
  const errorId = useId();
  return <div className="record-amount-filter" role="group" aria-label={label + "筛选"}>
    <span>{label}</span>
    <select aria-label={label + "比较方式"} value={filter.comparison}
      onChange={e => onChange({ ...filter, comparison: e.target.value as AmountComparison })}>
      <option value="gt">大于</option>
      <option value="lt">小于</option>
    </select>
    <label className="search">
      <input type="text" inputMode="decimal" aria-label={label + "金额（元）"} placeholder="金额（元）" value={filter.value}
        aria-invalid={invalid} aria-describedby={invalid ? errorId : undefined}
        onChange={e => onChange({ ...filter, value: e.target.value })} />
    </label>
    {invalid && <small id={errorId} className="record-filter-error" role="status">请输入金额，最多 6 位小数</small>}
  </div>;
}

export function Records(props: Props) {
  const { section, related } = props;
  const singleLine = section === "accounts" || section === "trunks";
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("");
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [billingMode, setBillingMode] = useState<Account["billingMode"] | "">("");
  const [balanceFilter, setBalanceFilter] = useState(emptyAmountFilter);
  const [creditFilter, setCreditFilter] = useState(emptyAmountFilter);
  const [peerIP, setPeerIP] = useState("");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(defaultPageSize);
  const results = useRef<HTMLDivElement>(null);
  function goToPage(nextPage: number) {
    if (results.current) results.current.scrollTop = 0;
    setPage(nextPage);
  }
  const balance = amountInMicros(balanceFilter.value);
  const credit = amountInMicros(creditFilter.value);
  const ip = normalizeIP(peerIP);
  const invalidIP = peerIP.trim() !== "" && ip === null;
  const ipErrorId = useId();
  const keyword = search.trim().toLowerCase();
  const isFiltered = Boolean(keyword || filter || billingMode) || balance !== null || credit !== null || ip !== null;
  let { data } = props;
  if (section === "accounts") {
    data = { ...data, accounts: data.accounts.filter(a => Boolean(a.closed) === (filter === "closed")) };
  }
  const relation = related && /^(accounts|extensions|trunks)\/[1-9]\d*$/.test(related) ? related : "";
  if (relation) data = relatedRecords(data, section, relation);
  const accountList = section === "accounts" || section === "carrierAccounts";
  const filterCount = [filter, billingMode, balanceFilter.value, creditFilter.value, pageSize !== defaultPageSize].filter(Boolean).length;
  if (accountList && (billingMode || balance !== null || credit !== null)) {
    data = { ...data, [section]: data[section].filter(account =>
      (!billingMode || account.billingMode === billingMode) &&
      matchesAmount(account.balance, balanceFilter.comparison, balance) &&
      matchesAmount(account.creditLimit, creditFilter.comparison, credit)) };
  }
  if (section === "trunks" && ip !== null) {
    data = { ...data, trunks: data.trunks.filter(trunk => trunk.accessMode === "dynamic"
      ? props.trunkOptions?.[trunk.id]?.registration?.ip === ip : trunk.sourceIp === ip || trunk.gatewayIp === ip) };
  }
  const rows = rowsFor({ ...props, data }).filter(row =>
    (!filter || filter === "closed" || String(row.enabled) === filter) &&
    row.values.join(" ").toLowerCase().includes(keyword));
  const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  const current = Math.min(pages, page);
  const controlsHeading = "操作";
  const columns = headings[section];
  return <section className={"records record-list" + (section === "carrierAccounts" ? " carrier-list" : "")}>
    <div className={"tools record-filters" + (filtersOpen ? " filters-open" : "")}>
      {relation && <a className="row-edit" href={"#" + section}>仅看关联 · 清除筛选</a>}
      <label className="search"><Search size={17} />
        <input type="search" aria-label="搜索记录" placeholder={section === "rates" ? "搜索前缀或费用…" : "搜索" + titles[section] + "…"}
          value={search} onChange={e => { setSearch(e.target.value); goToPage(1); }} />
      </label>
      {section === "carrierAccounts" && <button type="button" className="row-edit filter-toggle" aria-expanded={filtersOpen}
        onClick={() => setFiltersOpen(!filtersOpen)}>{filtersOpen ? "收起" : "筛选"}{filterCount ? " · " + filterCount : ""}</button>}
      <select aria-label="筛选状态" value={filter} onChange={e => { setFilter(e.target.value); goToPage(1); }}>
        <option value="">{section === "accounts" ? "未注销" : "全部状态"}</option>
        <option value="true">{section === "trunks" ? "有方向开启" : "已启用"}</option>
        <option value="false">{section === "trunks" ? "双向关闭" : "已停用"}</option>
        {section === "accounts" && <option value="closed">已注销</option>}
      </select>
      {accountList && <>
        <select aria-label="筛选付费模式" value={billingMode} onChange={e => { setBillingMode(e.target.value as typeof billingMode); goToPage(1); }}>
          <option value="">全部付费模式</option>
          <option value="prepaid">预付费</option>
          <option value="postpaid">后付费</option>
        </select>
        <AmountFilterInput label="余额" filter={balanceFilter} invalid={balanceFilter.value.trim() !== "" && balance === null}
          onChange={value => { setBalanceFilter(value); goToPage(1); }} />
        <AmountFilterInput label="欠费额度" filter={creditFilter} invalid={creditFilter.value.trim() !== "" && credit === null}
          onChange={value => { setCreditFilter(value); goToPage(1); }} />
      </>}
      {section === "trunks" && <div className="record-ip-filter">
        <label className="search"><span>对端 IP</span>
          <input type="search" value={peerIP} placeholder="IPv4 或 IPv6" spellCheck={false}
            aria-invalid={invalidIP} aria-describedby={invalidIP ? ipErrorId : undefined}
            onChange={e => { setPeerIP(e.target.value); goToPage(1); }} />
        </label>
        {invalidIP && <small id={ipErrorId} className="record-filter-error" role="status">请输入完整的 IPv4 或 IPv6 地址</small>}
      </div>}
      <PageSizeSelect size={pageSize} onChange={size => { setPageSize(size); goToPage(1); }} />
    </div>
    <RecordScroll ref={results} label={titles[section] + "列表滚动区"}>
      <table className={"access-list " + section} aria-label={titles[section] + "列表"}>
        <thead><tr>{columns.map(title => <th key={title} data-label={title}>{title}</th>)}<th>{controlsHeading}</th></tr></thead>
        <tbody>{rows.slice((current - 1) * pageSize, current * pageSize).map(row =>
          <tr key={row.id}>
            {columns.map((title, i) => <td key={title} data-label={title} title={singleLine ? row.values[i] : undefined}>
              {cell(title, row.values[i])}
              {row.balanceHold && title === "余额（元）" && <small className="balance-hold">余额停服</small>}
            </td>)}
            <td data-label={controlsHeading}>{row.controls}</td>
          </tr>)}</tbody>
      </table>
      {!rows.length && <div className="empty"><Inbox size={38} strokeWidth={1.4} />
        {isFiltered ? "没有符合条件的记录" : "暂无" + (section === "rates" ? "费率" : titles[section]) + "，可通过右上方按钮新增"}
      </div>}
    </RecordScroll>
    <PageControls pagination={{ page: current, pages, total: rows.length }} go={goToPage} label={titles[section] + "分页"} />
  </section>;
}
