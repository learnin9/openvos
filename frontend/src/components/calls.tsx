import { Inbox } from "lucide-react";
import { Fragment, ReactNode, useEffect, useRef, useState } from "react";
import { Access, CallRecord, CallTotals, HistoryPage, Recharge, request, titles } from "../lib/access";
import { duration, outcome, reasons } from "../lib/call-analysis";
import { micros, money } from "../lib/reports";
import { CallAnalysisDialog } from "./call-analysis";
import { CallExports } from "./call-exports";
import { CallPeriod, CallTimeRange } from "./call-time-range";
import { PageControls, PageSizeSelect, defaultPageSize } from "./pagination";
import { RecordScroll } from "./record-scroll";

const headings = {
  calls: ["呼叫时间", "方向", "原始主叫 / 被叫", "客户账户", "运营商结算账户", "来源 / 落地中继", "中继 IP", "客户应收（元）", "核算成本（元）", "毛利（元）", "呼叫结果", "操作"],
  recharges: ["入账时间", "账户", "充值（元）", "原余额（元）", "入账后（元）", "操作员", "充值单号", "备注"],
};
function date(value?: string | null, timeZone?: string) {
  return value ? new Date(value).toLocaleString("zh-CN", { hour12: false, timeZone }) : "—";
}

const callTimeZone = "Asia/Shanghai";

function pricing(row: CallRecord) {
  if (row.rejected) return "接入或选路被拒 · 未计费";
  if (row.direction === "inbound") return "免费";
  if (row.endedBy === "failed" || row.endedBy === "cancelled") return "未接通 · 0.00 元";
  if (row.debit) return "已扣 " + money(row.debit.amount) + " 元";
  if (row.charges) return micros(row.charges.sale) === 0n ? "零价 · 0.00 元" : "已核算 · 未扣费";
  if (row.pricingIssue) return "待核对";
  if (!row.endedAt) return "待挂断";
  if (!row.answeredAt) return "缺少接听事件";
  return "缺少历史费率";
}

export function CallDetails({ row, customer }: { row: CallRecord; customer: boolean }) {
  return <dl className="call-details" id={"call-" + row.id}>
    <div><dt>账户</dt><dd>{row.account || "—"}</dd></div>
    {!customer && <div><dt>{row.direction === "inbound" ? "来源中继" : "运营商"}</dt><dd>{row.carrier || "—"}</dd></div>}
    {!customer && <div><dt>中继 IP</dt><dd>{row.trunkIp || "—"}</dd></div>}
    {!customer && row.direction === "outbound" && <>
      <div><dt>运营商结算账户</dt><dd>{settlementLabel(row)}</dd></div>
    </>}
    {!customer && <>
      <div><dt>原始主叫 / 被叫</dt><dd>{row.caller || "—"} / {row.called}</dd></div>
      <div><dt>路由主叫 / 被叫</dt><dd>{row.routeCaller || "—"} / {row.routeCalled || "—"}</dd></div>
      <div><dt>出口主叫 / 被叫</dt><dd>{row.sentCaller || "—"} / {row.sentCalled || "—"}</dd></div>
    </>}
    {!customer && <div><dt>路由目标</dt><dd>{row.target || "—"}</dd></div>}
    <div><dt>接听时间</dt><dd>{date(row.answeredAt, callTimeZone)}</dd></div>
    <div><dt>结束时间</dt><dd>{date(row.endedAt, callTimeZone)}</dd></div>
    <div><dt>INVITE 响应</dt><dd>{row.sipCode || "—"}{row.failureReason && " · " + outcome(row)}</dd></div>
    {row.charges && <>
      <div><dt>客户应收</dt><dd>{money(row.charges.sale)} 元 · 计费 {row.charges.saleSeconds} 秒</dd></div>
      {!customer && <>
        <div><dt>运营商成本</dt><dd>{money(row.charges.cost)} 元 · 计费 {row.charges.costSeconds} 秒</dd></div>
        <div><dt>毛利</dt><dd>{money(row.charges.profit)} 元</dd></div>
      </>}
    </>}
    {row.debit && <DebitDetails label="客户" debit={row.debit} />}
    {!customer && row.carrierDebit && <DebitDetails label="运营商" debit={row.carrierDebit} />}
    {row.pricingIssue && <div><dt>待核对原因</dt><dd>{row.pricingIssue}</dd></div>}
    <div><dt>Call-ID</dt><dd>{row.callId}</dd></div>
  </dl>;
}

function DebitDetails({ label, debit }: { label: string; debit: NonNullable<CallRecord["debit"]> }) {
  return <>
    <div><dt>{label}扣费时间</dt><dd>{date(debit.createdAt, callTimeZone)}</dd></div>
    <div><dt>{label}实际扣费</dt><dd>{money(debit.amount)} 元</dd></div>
    <div><dt>{label}扣费前余额</dt><dd>{money(debit.balanceBefore)} 元</dd></div>
    <div><dt>{label}扣费后余额</dt><dd>{money(debit.balanceAfter)} 元</dd></div>
  </>;
}

function settlementLabel(row: CallRecord) {
  if (row.direction === "inbound" || !row.carrier && row.rejected) return "—";
  return row.carrierAccountId ? row.carrierAccountName + " · " + row.carrierAccountNumber : "未归属";
}

const internalColumns = [4, 5, 6, 8, 9];

function cells(row: CallRecord | Recharge, customer: boolean): ReactNode[] {
  if ("amount" in row) {
    const account = row.carrierAccountId ? `运营商 · ${row.carrierName} · ${row.accountCode}` : "客户 · " + row.accountCode;
    return [date(row.createdAt, callTimeZone), account, <strong key="amount" className="credit">+{money(row.amount)}</strong>,
      money(row.balanceBefore), money(row.balanceAfter), row.operator, row.reference, row.note || "—"];
  }
  const incoming = row.direction === "inbound";
  const charge = (value?: string) => value == null ? (incoming && !row.rejected ? "0.00" : "—") : money(value);
  const length = duration(row);
  const trunk = row.carrier || "—";
  const trunkCell = incoming && row.target
    ? <span className="call-stack" key="trunk"><span>{trunk}</span><small>目标 {row.target}</small></span>
    : trunk;
  const values = [date(row.createdAt, callTimeZone), <span key="direction" className={incoming ? "online" : "offline"}>{incoming ? "呼入" : "呼出"}</span>,
    <span className="call-stack" key="numbers"><span>{row.caller || "—"}</span><span>{row.called || "—"}</span></span>,
    row.account || "—", settlementLabel(row), trunkCell, row.trunkIp || "—",
    charge(row.charges?.sale), charge(row.charges?.cost), charge(row.charges?.profit),
    <span className="call-stack" key="outcome"><span className={row.endedBy === "failed" ? "debt" : undefined}>
      {outcome(row)}{length && " · " + length}</span><small>{pricing(row)}</small></span>];
  return customer ? values.filter((_, i) => !internalColumns.includes(i)) : values;
}

function ReportTotals({ totals }: { totals: CallTotals }) {
  return <dl aria-label="账期汇总" className="call-totals">
    <div><dt>呼叫记录</dt><dd>{totals.count} 条 · 已核算 {totals.rated} 条</dd></div>
    <div><dt>客户应收</dt><dd>{money(totals.sale)} 元</dd></div>
    {totals.cost !== undefined && <div><dt>运营商核算成本</dt><dd>{money(totals.cost)} 元</dd></div>}
    {totals.profit !== undefined && <div><dt>毛利</dt><dd>{money(totals.profit)} 元</dd></div>}
  </dl>;
}

function searchFields(form: HTMLFormElement) {
  const search = new URLSearchParams();
  for (const [field, value] of new FormData(form)) {
    const term = String(value).trim();
    if (term) search.set(field, term);
  }
  return search.toString();
}

export function HistoryRecords({ section, access }: { section: "calls" | "recharges"; access: Access }) {
  const [filter, setFilter] = useState("");
  const [reference, setReference] = useState("");
  const [carrierAccount, setCarrierAccount] = useState("");
  const [customer, setCustomer] = useState("");
  const [period, setPeriod] = useState<CallPeriod>(null);
  const [callSearch, setCallSearch] = useState("");
  const [draft, setDraft] = useState("");
  const [revision, setRevision] = useState(0);
  const dirty = draft !== callSearch;
  const [pageSize, setPageSize] = useState(defaultPageSize);
  const [page, setPage] = useState(1);
  const [data, setData] = useState<HistoryPage<CallRecord | Recharge> & { totals?: CallTotals }>();
  const [error, setError] = useState("");
  const [expanded, setExpanded] = useState("");
  const [analysisId, setAnalysisId] = useState("");
  const [resultFilter, setResultFilter] = useState("");
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [totalsRequested, setTotalsRequested] = useState(false);
  const results = useRef<HTMLDivElement>(null);
  const minSeconds = useRef<HTMLInputElement>(null);
  const reconcile = Boolean(carrierAccount || customer || period || callSearch);
  const live = section === "calls" && page === 1 && !reconcile && !totalsRequested;
  const query = new URLSearchParams(callSearch);
  query.set("direction", filter);
  const diagnostics = section === "calls" && !customer && !carrierAccount;
  if (diagnostics) {
    query.set("includeRejected", "1");
    if (resultFilter) query.set("outcome", resultFilter);
  }
  if (carrierAccount) query.set("carrierAccount", carrierAccount);
  if (customer) query.set("accountId", customer);
  if (period && "month" in period) query.set("month", period.month);
  if (period && "startTime" in period) {
    query.set("startTime", period.startTime);
    query.set("endTime", period.endTime);
  }
  const callQuery = query.toString();
  function resetPage() {
    setPage(1);
    setTotalsRequested(false);
  }
  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    if (results.current) results.current.scrollTop = 0;
    setData(undefined);
    setExpanded("");
    setError("");
    async function load() {
      if (pending || controller.signal.aborted) return;
      pending = true;
      try {
        const result = section === "calls"
          ? await request(`calls?${callQuery}&page=${page}&size=${pageSize}${totalsRequested ? "&summary=1" : ""}`, "GET", undefined, controller.signal)
          : await request(`recharges?${filter}&reference=${encodeURIComponent(reference)}&page=${page}&size=${pageSize}`, "GET", undefined, controller.signal);
        if (!controller.signal.aborted) {
          setData(result);
          setError("");
        }
      } catch (err) {
        if (!controller.signal.aborted) setError((err as Error).message);
      } finally { pending = false; }
    }
    function check() { if (!document.hidden) void load(); }
    void load();
    const timer = live ? window.setInterval(check, 3000) : undefined;
    if (live) document.addEventListener("visibilitychange", check);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", check);
    };
  }, [section, filter, reference, access, live, callQuery, page, pageSize, totalsRequested, revision]);
  const columns = customer ? headings.calls.filter((_, i) => !internalColumns.includes(i)) : headings[section];
  const filterCount = [filter, resultFilter, carrierAccount, customer, pageSize !== defaultPageSize, query.get("trunkIp"), query.get("minSeconds")].filter(Boolean).length;
  return <section className={"records record-list calls" + (filtersOpen ? " filters-open" : "")}>
    <div className={section === "calls" ? "tools call-filter-toolbar" : "tools"}>
      {section === "calls" && <CallTimeRange period={period} onApply={value => { setPeriod(value); resetPage(); }} />}
      {section === "calls" && <button type="button" className="row-edit filter-toggle" aria-expanded={filtersOpen}
        onClick={() => {
          if (!filtersOpen || minSeconds.current?.reportValidity()) setFiltersOpen(!filtersOpen);
        }}>{filtersOpen ? "收起" : "筛选"}{filterCount ? " · " + filterCount : ""}</button>}
      <select aria-label={section === "calls" ? "呼叫方向" : "充值账户"} value={filter}
        disabled={section === "calls" && !!carrierAccount}
        onChange={e => { setFilter(e.target.value); resetPage(); }}>
        {section === "calls" ? <>
          <option value="">全部方向</option><option value="inbound">呼入</option><option value="outbound">呼出</option>
        </> : <>
          <option value="">全部账户</option>
          <optgroup label="客户账户">
            <option value="accountId=all">全部客户账户</option>
            {access.accounts.map(a => <option key={a.id} value={"accountId=" + a.id}>{a.code} · {a.name}{a.closed && "（已注销）"}</option>)}
          </optgroup>
          <optgroup label="运营商结算账户">
            <option value="carrierAccountId=all">全部运营商结算账户</option>
            {access.carrierAccounts.map(a => <option key={a.id} value={"carrierAccountId=" + a.id}>{a.name} · {a.number}</option>)}
          </optgroup>
        </>}
      </select>
      {section === "calls" && <>
        {diagnostics && <select aria-label="呼叫结果" value={resultFilter} onChange={e => { setResultFilter(e.target.value); resetPage(); }}>
          <option value="">全部结果</option>
          <option value="answered">已接通</option>
          <option value="failed">全部失败</option>
          <option value="rejected">接入或选路被拒</option>
          <option value="cancelled">已取消</option>
          <option value="486">忙线</option><option value="408">请求超时</option>
          <optgroup label="具体失败原因">{Object.entries(reasons).map(([key, [label]]) =>
            <option key={key} value={key}>{label}</option>)}</optgroup>
        </select>}
        <select aria-label="筛选运营商结算账户" value={carrierAccount} onChange={e => {
          setCarrierAccount(e.target.value);
          setResultFilter("");
          if (e.target.value) { setFilter("outbound"); setCustomer(""); }
          resetPage();
        }}>
          <option value="">全部结算账户</option>
          <option value="unassigned">未归属结算账户</option>
          {access.carrierAccounts.map(a => <option key={a.id} value={a.id}>{a.name} · {a.number}</option>)}
        </select>
        <select aria-label="筛选客户账户" value={customer} onChange={e => {
          setCustomer(e.target.value);
          setResultFilter("");
          if (e.target.value && carrierAccount) { setCarrierAccount(""); setFilter(""); }
          resetPage();
        }}>
          <option value="">全部客户账户</option>
          {access.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}{a.closed && "（已注销）"}</option>)}
        </select>
        <PageSizeSelect size={pageSize} onChange={size => { setPageSize(size); resetPage(); }} />
        {(reconcile || resultFilter) && <button type="button" className="row-edit" disabled={dirty || totalsRequested} onClick={() => setTotalsRequested(true)}>汇总</button>}
        <CallExports query={callQuery} dirty={dirty} scope={customer ? "customer" : carrierAccount && carrierAccount !== "unassigned" ? "carrier" : ""} access={access} />
        {live && !error && <span>今日话单 · 每 3 秒刷新</span>}
        {diagnostics && <span>接入或选路被拒计入失败话务，不计费、不参与对账</span>}
        {customer && <span className="basis-full" role="status">客户对账仅显示原始号码。选回「全部客户账户」后，可在详情查看路由和送出号码。</span>}
      </>}
      {section === "recharges" && <label className="search"><input type="search" aria-label="查询充值单号"
        placeholder="输入完整充值单号" maxLength={64} value={reference}
        onChange={e => { setReference(e.target.value.trim()); resetPage(); }} /></label>}
      {section === "recharges" && (reference || filter) && <button type="button" className="row-edit"
        onClick={() => { setReference(""); setFilter(""); resetPage(); }}>清空筛选</button>}
      {section === "recharges" && <PageSizeSelect size={pageSize} onChange={size => { setPageSize(size); resetPage(); }} />}
    </div>
    {section === "calls" &&
      <form className="tools call-search" aria-label="话单筛选" onInput={event => setDraft(searchFields(event.currentTarget))} onSubmit={event => {
        event.preventDefault();
        const search = searchFields(event.currentTarget);
        setCallSearch(search);
        setDraft(search);
        setRevision(v => v + 1);
        resetPage();
      }} onReset={() => { setDraft(""); setCallSearch(""); resetPage(); }}>
        <label><span>原始主叫</span><input type="search" name="caller" placeholder="*30*" maxLength={128} /></label>
        <label><span>原始被叫</span><input type="search" name="called" placeholder="*135*" maxLength={64} /></label>
        <label className="advanced-filter"><span>接通时长 ≥</span><input ref={minSeconds} type="number" name="minSeconds" min="0" max="4294967295" step="1" placeholder="秒" aria-label="最低接通时长（秒）" onInvalid={() => setFiltersOpen(true)} /></label>
        <label className="advanced-filter"><span>中继 IP</span><input type="search" name="trunkIp" placeholder="IPv4 或 IPv6" maxLength={45} /></label>
        <button type="submit" className="button button--primary">查询</button>
        <button type="reset" className="row-edit" title="保留时间、账户和方向">清空明细条件</button>
        {dirty && <p className="basis-full" role="status">明细条件尚未应用。点击「查询」更新话单、汇总和导出范围。</p>}
      </form>}
    {data?.totals && <ReportTotals totals={data.totals} />}
    {error && <div role="alert">{error}{data && "。当前显示上次读取的结果。"} <button type="button" onClick={() => setRevision(v => v + 1)}>重试</button></div>}
    <RecordScroll ref={results} label={section === "calls" ? "话单列表滚动区" : "充值流水滚动区"}>
      <table className={section === "calls" ? "call-list" : "recharge-list"} aria-label={titles[section]}><thead><tr>{columns.map(h => <th key={h} data-label={h}>{h}</th>)}</tr></thead>
        <tbody>{data?.rows.map(row => <Fragment key={row.id}>
          <tr>{cells(row, !!customer).map((cell, i) => <td key={columns[i]} data-label={columns[i]}>{cell}</td>)}
            {"direction" in row && <td data-label="操作">
              {!customer && <button type="button" className="row-edit" aria-haspopup="dialog"
                onClick={() => setAnalysisId(row.id)}>分析结果</button>}
              <button type="button" className="row-edit"
              aria-expanded={expanded === row.id} aria-controls={expanded === row.id ? "call-" + row.id : undefined}
              onClick={() => setExpanded(expanded === row.id ? "" : row.id)}>{expanded === row.id ? "收起" : "详情"}</button></td>}
          </tr>
          {"direction" in row && expanded === row.id && <tr className="details-row">
            <td colSpan={columns.length}><CallDetails row={row} customer={!!customer} /></td>
          </tr>}
        </Fragment>)}</tbody>
      </table>
      {!error && !data?.rows.length && <div className="empty"><Inbox size={36} />{data ? "暂无符合条件的" + titles[section] : "正在加载…"}</div>}
    </RecordScroll>
    {data?.pagination && <PageControls pagination={data.pagination} go={setPage} label={section === "calls" ? "话单分页" : "充值流水分页"} />}
    {analysisId && !customer && <CallAnalysisDialog key={analysisId} id={analysisId} onClose={() => setAnalysisId("")} />}
  </section>;
}
