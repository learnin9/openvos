import { Dropdown } from "@heroui/react";
import { ChevronDown, Inbox, RotateCcw, Search } from "lucide-react";
import { ReactNode, useId, useRef, useState } from "react";
import { Access, AccessSection, Account, Binding, Rate, Trunk, TrunkOptionsStatus, titles, groupLabel } from "../lib/access";
import { AmountComparison, amountInMicros, matchesAmount, normalizeIP, overviewRecords } from "../lib/record-filters";
import { micros, money } from "../lib/reports";
import { callerSetup } from "../lib/dial";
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
  related?: string;
  overviewView: string | null;
  statusFailed: boolean;
  trunkOptions?: TrunkOptionsStatus | null;
};
type Row = { id: string; values: string[]; enabled: boolean; controls: ReactNode; balanceHold?: boolean; needsReview?: boolean };
const headings = {
  mappings: ["编号", "客户中继", "接收后主叫", "平台话机", "话机账户", "映射后被叫", "主叫映射条件", "备注"],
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

type RowAction = { label: string; run: () => void; danger?: boolean };

function MoreActions({ label, pending, actions }: { label: string; pending: boolean; actions: RowAction[] }) {
  const trigger = useRef<HTMLButtonElement>(null);
  return <Dropdown>
    <Dropdown.Trigger ref={trigger} className="row-edit more-trigger" isDisabled={pending} aria-label={label + " 的更多操作"}>
      更多<ChevronDown size={14} aria-hidden />
    </Dropdown.Trigger>
    <Dropdown.Popover placement="bottom end" className="more-popover">
      <Dropdown.Menu aria-label={label + " 的更多操作"}>
        {actions.map(action => <Dropdown.Item key={action.label} id={action.label} textValue={action.label}
          className={action.danger ? "menu-danger" : undefined} onAction={() => requestAnimationFrame(() => {
            // 等待菜单退出焦点范围，让原生对话框记住当前行的触发按钮。
            if (!trigger.current || trigger.current.disabled) return;
            trigger.current.focus({ preventScroll: true });
            action.run();
          })}>{action.label}</Dropdown.Item>)}
      </Dropdown.Menu>
    </Dropdown.Popover>
  </Dropdown>;
}

function rowsFor({ section, data, pending, change, edit, trunkOptions, groupId, editRate, bind, recharge, remove, statusFailed }: Props): Row[] {
  const groups = new Map(data.rateGroups.map(g => [g.id, groupLabel(g)]));
  const defaults = new Map(data.accounts.map(a => [a.id, groups.get(a.rateGroupId ?? "")]));
  const carrierAccounts = new Map(data.carrierAccounts.map(a => [a.id, a]));
  const accounts = new Map(data.accounts.map(a => [a.id, a.name + " · " + a.code]));
  const trunks = new Map(data.trunks.map(t => [t.id, t.code]));
  const extensions = new Map(data.extensions.map(e => [e.id, e.username + "@" + e.domain]));
  function toggle(id: string, key: string, active: boolean, label: string, name: string) {
    return <button type="button" role="switch" aria-checked={active} disabled={pending}
      aria-label={name + " " + (key === "enabled" ? "启用状态" : label)}
      onClick={() => change(id, { [key]: !active })} className="toggle">
      <span />{label}
    </button>;
  }
  function row(item: { id: string; enabled: boolean }, ...values: string[]): Row {
    return { ...item, values, controls: toggle(item.id, "enabled", item.enabled, item.enabled ? "启用" : "停用", titles[section] + " " + values[0] + " #" + item.id) };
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
      {section === "extensions" && <a className="row-edit" href={"#mappings?related=extensions/" + record.id}
        aria-label={label + " 的号码变换"}>号码变换</a>}
      {deletion(record.id, label)}
    </div> };
  }
  switch (section) {
    case "mappings": {
      const devices = new Map(data.trunks.map(t => [t.id, t]));
      const phones = new Map(data.extensions.map(e => [e.id, e]));
      return data.mappings.map(m => {
        const trunk = devices.get(m.customerId);
        const missing = trunk && callerSetup(trunk);
        const status = m.needsReview ? "需重新核对" : !m.enabled ? "映射停用" : !phones.get(m.extensionId)?.enabled ? "话机停用，命中拒呼" :
          !trunk || trunk.kind !== "customer" ? "中继不可用" : missing ? "未开启「" + missing + "」" :
          trunk.plan?.billExtension ? "按话机账户计费" : "按中继账户计费";
        const record = row(m, "#" + m.id, trunks.get(m.customerId) ?? "—", m.caller,
          m.needsReview ? m.username : extensions.get(m.extensionId) ?? m.username,
          accounts.get(m.accountId) ?? "—", m.called, status, m.note || "—");
        if (m.needsReview) record.controls = <span className="offline">待核对</span>;
        else record.controls = <>{record.controls}
          <button type="button" className="row-edit" disabled={pending} aria-label={"预览号码映射 " + m.caller}
            onClick={() => edit({mode: "preview", previewMapping: m})}>预览</button></>;
        return editable(record, "号码映射 " + m.caller, () => edit({ mode: "mappings", mapping: m }));
      });
    }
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
        const balanceHold = Boolean(a.monthlyMinimumDue || a.monthlyMinimumHold) && micros(a.balance) <= 0n;
        return { ...record, balanceHold, controls: <div className="directions">{record.controls}
          <button type="button" className="row-edit" disabled={pending} aria-label={"编辑账户 " + a.code}
            onClick={() => edit({ mode: "accounts", accountProfile: a })}>编辑</button>
          <button type="button" className="row-edit" disabled={pending} aria-label={"调整欠费额度 " + a.code}
            onClick={() => edit({ mode: "accounts", creditAccount: a })}>额度</button>
          <button type="button" className="row-edit" disabled={pending} aria-label={"充值 " + a.code} onClick={() => recharge(a.id)}>充值</button>
          <MoreActions label={"账户 " + a.code} pending={pending} actions={[
            { label: "绑定费率", run: () => bind({ ...a, kind: "account" }) },
            { label: "月最低消费", run: () => edit({ mode: "accounts", minimumAccount: a }) },
            { label: "查看号码映射", run: () => { window.location.hash = "mappings?related=accounts/" + a.id; } },
            ...(!a.enabled ? [{ label: "注销账户", danger: true, run: () => remove({ section, id: a.id, action: "close" }) }] : []),
            { label: "删除账户", danger: true, run: () => remove({ section, id: a.id, action: "delete" }) },
          ]} />
        </div> };
      });
    }
    case "extensions":
      return data.extensions.map(e => {
        const record = row(e, e.username, e.domain, accounts.get(e.accountId)!, statusFailed ? "状态不可用" : e.online ? "在线" : "离线", callLimit(e.maxCalls));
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
            {toggle(t.id, "allowReceive", t.allowReceive, "接收", t.code)}
            {toggle(t.id, "allowSend", t.allowSend, "送话", t.code)}
            <button type="button" className="row-edit" disabled={pending}
              aria-label={`编辑中继 ${t.code}`} onClick={() => edit({ mode: "trunks", trunk: t })}>编辑</button>
            {t.kind === "customer" ? <a className="row-edit" href={"#mappings?related=trunks/" + t.id} aria-label={t.code + " 的号码变换"}>号码变换</a> :
              <button type="button" className="row-edit" disabled={pending} aria-label={t.code + " 的拨号规则"}
                onClick={() => edit({ mode: "trunks", trunk: t, openPlan: true })}>拨号规则</button>}
            <MoreActions label={"中继 " + t.code} pending={pending} actions={[
              { label: "绑定费率", run: () => bind(t) },
              ...(t.kind === "carrier" ? [{ label: "绑定结算账户", run: () => edit({ mode: "carrierBinding", trunk: t }) }] : []),
              { label: "删除中继", danger: true, run: () => remove({ section, id: t.id, action: "delete" }) },
            ]} />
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
  if (title === "主叫映射条件" && /未开|拒呼|核对|不可用/.test(text)) return <span className="mapping-issue">{text}</span>;
  if (title === "注册状态") return <span className={text === "在线" ? "online" : "offline"}>{text}</span>;
  // 只格式化可见单元格，保留搜索、筛选和编辑使用的原始金额。
  if (title.endsWith("（元）") && /^-?\d/.test(text)) {
    const amount = money(text);
    return title === "余额（元）" && amount.startsWith("-") ? <span className="debt">{amount}</span> : amount;
  }
  if (title === "中继状态" && text !== "—") {
    return <span className={text === "双向正常" || text === "已注册" ? "online" : text === "主动探测失败" ? "offline probe-failed" : "offline"}>{text}</span>;
  }
  if (["对端地址", "角色 / 接入", "最近注册 / 到期"].includes(title) && text.includes("\n")) {
    const [primary, secondary] = text.split("\n");
    return <><span className="trunk-line">{primary}</span><small className="trunk-line">{secondary}</small></>;
  }
  return text;
}

function recordValue(section: AccessSection, row: Row, title: string, value: string) {
  if (section === "accounts" && value !== "0" && (title === "话机数" || title === "客户中继数")) {
    const phones = title === "话机数";
    const target = phones ? "extensions" : "trunks";
    return <a className="count-link" href={"#" + target + "?related=accounts/" + row.id}
      aria-label={"查看 " + row.values[0] + " 的 " + value + (phones ? " 部话机" : " 条客户中继")}>{value}</a>;
  }
  return cell(title, value);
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
  const invalidBalance = balanceFilter.value.trim() !== "" && balance === null;
  const invalidCredit = creditFilter.value.trim() !== "" && credit === null;
  const invalid = invalidIP || invalidBalance || invalidCredit;
  const ipErrorId = useId();
  const keyword = search.trim().toLowerCase();
  const isFiltered = Boolean(keyword || filter || billingMode || peerIP || balanceFilter.value || creditFilter.value);
  function clearFilters() {
    setSearch("");
    setFilter("");
    setBillingMode("");
    setBalanceFilter(emptyAmountFilter);
    setCreditFilter(emptyAmountFilter);
    setPeerIP("");
    goToPage(1);
  }
  const scope = overviewRecords(props.data, section, props.overviewView, props.trunkOptions, props.statusFailed);
  const awaitingStatus = scope && !scope.data;
  let data = scope?.data ?? props.data;
  if (section === "accounts") {
    data = { ...data, accounts: data.accounts.filter(a => Boolean(a.closed) === (filter === "closed")) };
  }
  const accountList = section === "accounts" || section === "carrierAccounts";
  const filterCount = [filter, billingMode, balanceFilter.value, creditFilter.value, peerIP].filter(Boolean).length;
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
  const rows = invalid || awaitingStatus ? [] : rowsFor({ ...props, data }).filter(row =>
    (filter === "review" ? row.needsReview :
      !filter || filter === "closed" || String(row.enabled) === filter) &&
    row.values.join(" ").toLowerCase().includes(keyword));
  const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  const current = Math.min(pages, page);
  const controlsHeading = "操作";
  const columns = headings[section];
  return <section className="records record-list access-records">
    {(scope || related) && <div className="related-filter">
      <span>{scope ? "运营总览 · " + scope.label : "仅看关联 · " + related}</span>
      <a className="row-edit" href={"#" + section}>查看全部{titles[section]}</a>
    </div>}
    <div className={"tools record-filters" + (filtersOpen ? " filters-open" : "")}>
      <label className="search"><Search size={17} />
        <input type="search" aria-label="搜索记录" placeholder={section === "rates" ? "搜索前缀或费用" :
          section === "mappings" ? "搜索编号、主被叫、话机或中继" : section === "accounts" ? "搜索账户编码、名称或联系方式" : "搜索" + titles[section]}
          value={search} onChange={e => { setSearch(e.target.value); goToPage(1); }} />
      </label>
      {(accountList || section === "trunks") && <button type="button" className="row-edit filter-toggle" aria-expanded={filtersOpen}
        onClick={() => setFiltersOpen(!filtersOpen)}>{filtersOpen ? "收起" : "筛选"}{filterCount ? " · " + filterCount : ""}</button>}
      <select aria-label="筛选状态" value={filter} onChange={e => { setFilter(e.target.value); goToPage(1); }}>
        <option value="">{section === "accounts" ? "未注销" : "全部状态"}</option>
        <option value="true">{section === "trunks" ? "有方向开启" : "已启用"}</option>
        <option value="false">{section === "trunks" ? "双向关闭" : "已停用"}</option>
        {section === "mappings" && <option value="review">待核对</option>}
        {section === "accounts" && <option value="closed">已注销</option>}
      </select>
      {accountList && <>
        <select aria-label="筛选付费模式" value={billingMode} onChange={e => { setBillingMode(e.target.value as typeof billingMode); goToPage(1); }}>
          <option value="">全部付费模式</option>
          <option value="prepaid">预付费</option>
          <option value="postpaid">后付费</option>
        </select>
        <AmountFilterInput label="余额" filter={balanceFilter} invalid={invalidBalance}
          onChange={value => { setBalanceFilter(value); goToPage(1); }} />
        <AmountFilterInput label="欠费额度" filter={creditFilter} invalid={invalidCredit}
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
      {isFiltered && <button type="button" className="row-edit clear-filters" onClick={clearFilters}>
        <RotateCcw size={14} aria-hidden />清空筛选
      </button>}
    </div>
    <RecordScroll ref={results} label={titles[section] + "列表滚动区"}>
      <table className={"access-list " + section} aria-label={titles[section] + "列表"}>
        <thead><tr>{columns.map(title => <th key={title} data-label={title}>{title}</th>)}<th>{controlsHeading}</th></tr></thead>
        <tbody>{rows.slice((current - 1) * pageSize, current * pageSize).map(row =>
          <tr key={row.id}>
            {columns.map((title, i) => <td key={title} data-label={title} title={singleLine ? row.values[i] : undefined}>
              {recordValue(section, row, title, row.values[i])}
              {row.balanceHold && title === "余额（元）" && <small className="balance-hold">余额停服</small>}
            </td>)}
            <td data-label={controlsHeading}>{row.controls}</td>
          </tr>)}</tbody>
      </table>
      {!rows.length && <div className="empty" role="status"><Inbox size={32} strokeWidth={1.5} />
        {awaitingStatus ? (props.statusFailed ? "注册状态暂不可用" : "正在读取注册状态…") :
          invalid ? "请修正或清空筛选条件后查看记录" : isFiltered ? "没有符合条件的记录" :
          scope ? "当前暂无" + scope.label : related ? "当前对象没有关联记录" :
          "暂无" + (section === "rates" ? "费率" : section === "mappings" ? "号码映射" : titles[section]) + "，请使用上方的新增按钮"}
      </div>}
    </RecordScroll>
    {!invalid && !awaitingStatus && <PageControls pagination={{ page: current, pages, total: rows.length }} go={goToPage} label={titles[section] + "分页"}
      sizeSelect={<PageSizeSelect size={pageSize} onChange={size => { setPageSize(size); goToPage(1); }} />} />}
  </section>;
}
