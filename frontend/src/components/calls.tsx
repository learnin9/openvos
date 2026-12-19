import { ChevronLeft, ChevronRight, ChevronsLeft, ChevronsRight, Inbox } from "lucide-react";
import { Fragment, ReactNode, useEffect, useRef, useState } from "react";
import { Access, CallPagination, CallRecord, CallTotals, HistoryPage, Recharge, request, titles } from "../lib/access";
import { CallExports } from "./call-exports";
import { CallPeriod, CallTimeRange } from "./call-time-range";

const headings = {
  calls: ["呼叫时间", "方向", "主叫 / 被叫", "客户账户", "运营商结算账户", "来源 / 落地中继", "中继 IP", "客户应收（元）", "核算成本（元）", "毛利（元）", "呼叫结果", "操作"],
  recharges: ["入账时间", "账户", "充值（元）", "原余额（元）", "入账后（元）", "操作员", "充值单号", "备注"],
};
function date(value?: string | null, timeZone?: string) {
  return value ? new Date(value).toLocaleString("zh-CN", { hour12: false, timeZone }) : "—";
}

const callTimeZone = "Asia/Shanghai";

function outcome(c: CallRecord) {
  if (c.endedBy === "cancelled") return "已取消";
  if (c.endedBy === "failed" && c.sipCode === 480) {
    if (c.failureReason === "over_limit") return "并发已满";
    if (c.failureReason === "offline") return "话机离线";
  }
  if (c.endedBy === "failed") return ({ 480: "暂不可用", 486: "忙线", 408: "请求超时" } as Record<number, string>)[c.sipCode] ?? "未接通";
  if (c.endedAt) return c.endedBy === "caller" ? "主叫挂断" : "被叫挂断";
  return c.answeredAt ? "已接听" : "已收到请求";
}

function pricing(row: CallRecord) {
  if (row.direction === "inbound") return "免费";
  if (row.endedBy === "failed" || row.endedBy === "cancelled") return "未接通 · 0 元";
  if (row.debit) return "已扣 " + row.debit.amount + " 元";
  if (row.charges) return row.charges.sale === "0" ? "零价 · 0 元" : "已核算 · 未扣费";
  if (row.pricingIssue) return "待核对";
  if (!row.endedAt) return "待挂断";
  if (!row.answeredAt) return "缺少接听事件";
  return "缺少历史费率";
}

function CallDetails({ row, customer }: { row: CallRecord; customer: boolean }) {
  return <dl className="call-details" id={"call-" + row.id}>
    <div><dt>账户</dt><dd>{row.account}</dd></div>
    {!customer && <div><dt>{row.direction === "inbound" ? "来源中继" : "运营商"}</dt><dd>{row.carrier || "—"}</dd></div>}
    {!customer && <div><dt>中继 IP</dt><dd>{row.trunkIp || "—"}</dd></div>}
    {!customer && row.direction === "outbound" && <>
      <div><dt>运营商结算账户</dt><dd>{settlementLabel(row)}</dd></div>
      <div><dt>实际送出被叫</dt><dd>{row.sentCalled || "—"}</dd></div>
    </>}
    {!customer && <div><dt>路由目标</dt><dd>{row.target}</dd></div>}
    <div><dt>接听时间</dt><dd>{date(row.answeredAt, callTimeZone)}</dd></div>
    <div><dt>结束时间</dt><dd>{date(row.endedAt, callTimeZone)}</dd></div>
    <div><dt>INVITE 响应</dt><dd>{row.sipCode || "—"}{row.failureReason && " · " + outcome(row)}</dd></div>
    {row.charges && <>
      <div><dt>客户应收</dt><dd>{row.charges.sale} 元 · 计费 {row.charges.saleSeconds} 秒</dd></div>
      {!customer && <>
        <div><dt>运营商成本</dt><dd>{row.charges.cost} 元 · 计费 {row.charges.costSeconds} 秒</dd></div>
        <div><dt>毛利</dt><dd>{row.charges.profit} 元</dd></div>
      </>}
    </>}
    {row.debit && <>
      <div><dt>扣费时间</dt><dd>{date(row.debit.createdAt, callTimeZone)}</dd></div>
      <div><dt>实际扣费</dt><dd>{row.debit.amount} 元</dd></div>
      <div><dt>扣费前余额</dt><dd>{row.debit.balanceBefore} 元</dd></div>
      <div><dt>扣费后余额</dt><dd>{row.debit.balanceAfter} 元</dd></div>
    </>}
    {row.pricingIssue && <div><dt>待核对原因</dt><dd>{row.pricingIssue}</dd></div>}
    <div><dt>Call-ID</dt><dd>{row.callId}</dd></div>
  </dl>;
}

function settlementLabel(row: CallRecord) {
  if (row.direction === "inbound") return "—";
  return row.carrierAccountId ? row.carrierAccountName + " · " + row.carrierAccountNumber : "未归属";
}

const internalColumns = [4, 5, 6, 8, 9];

function cells(row: CallRecord | Recharge, customer: boolean): ReactNode[] {
  if ("amount" in row) {
    return [date(row.createdAt), row.accountCode, <strong key="amount" className="credit">+{row.amount}</strong>,
      row.balanceBefore, row.balanceAfter, row.operator, row.reference, row.note || "—"];
  }
  const incoming = row.direction === "inbound";
  let duration = "—";
  if (row.answeredAt && row.endedAt) {
    const ms = Date.parse(row.endedAt) - Date.parse(row.answeredAt);
    duration = ms < 0 ? "待核对" : ms < 1000 ? "不足 1 秒" : Math.floor(ms / 1000) + " 秒";
  }
  const trunk = row.carrier || "—";
  const trunkCell = incoming && row.target
    ? <span className="call-stack" key="trunk"><span>{trunk}</span><small>转接至 {row.target}</small></span>
    : trunk;
  const values = [date(row.createdAt, callTimeZone), <span key="direction" className={incoming ? "online" : "offline"}>{incoming ? "呼入" : "呼出"}</span>,
    <span className="call-stack" key="numbers"><span>{row.caller || "—"}</span><span>{row.called}</span></span>,
    row.account, settlementLabel(row), trunkCell, row.trunkIp || "—",
    row.charges?.sale ?? (incoming ? "0" : "—"), row.charges?.cost ?? (incoming ? "0" : "—"),
    row.charges?.profit ?? (incoming ? "0" : "—"),
    <span className="call-stack" key="outcome"><span className={row.failureReason === "over_limit" ? "debt" : undefined}>
      {outcome(row)}{duration !== "—" && " · " + duration}</span><small>{pricing(row)}</small></span>];
  return customer ? values.filter((_, i) => !internalColumns.includes(i)) : values;
}

function ReportTotals({ totals }: { totals: CallTotals }) {
  return <dl aria-label="账期汇总" className="call-totals">
    <div><dt>呼叫记录</dt><dd>{totals.count} 条 · 已核算 {totals.rated} 条</dd></div>
    <div><dt>客户应收</dt><dd>{totals.sale} 元</dd></div>
    {totals.cost !== undefined && <div><dt>运营商核算成本</dt><dd>{totals.cost} 元</dd></div>}
    {totals.profit !== undefined && <div><dt>毛利</dt><dd>{totals.profit} 元</dd></div>}
  </dl>;
}

function CallPages({ pagination, go }: { pagination: CallPagination; go: (page: number) => void }) {
  const { page, pages, total } = pagination;
  let numbers: number[];
  if (pages <= 7) numbers = Array.from({ length: pages }, (_, i) => i + 1);
  else if (page <= 4) numbers = [1, 2, 3, 4, 5, 0, pages];
  else if (page >= pages - 3) numbers = [1, 0, pages - 4, pages - 3, pages - 2, pages - 1, pages];
  else numbers = [1, 0, page - 1, page, page + 1, 0, pages];

  return <footer className="call-pagination">
    <span>共 {total.toLocaleString("zh-CN")} 条</span>
    <nav aria-label="话单分页">
      <button type="button" disabled={page === 1} onClick={() => go(1)} aria-label="首页"><ChevronsLeft size={17} /></button>
      <button type="button" disabled={page === 1} onClick={() => go(page - 1)} aria-label="上一页"><ChevronLeft size={17} /></button>
      {numbers.map((number, i) => number === 0 ? <span key={`gap-${i}`} aria-hidden="true">…</span> :
        <button type="button" key={number} aria-label={`第 ${number} 页`} aria-current={number === page ? "page" : undefined}
          onClick={() => go(number)}>{number}</button>)}
      <button type="button" disabled={page === pages} onClick={() => go(page + 1)} aria-label="下一页"><ChevronRight size={17} /></button>
      <button type="button" disabled={page === pages} onClick={() => go(pages)} aria-label="末页"><ChevronsRight size={17} /></button>
    </nav>
  </footer>;
}

export function HistoryRecords({ section, access }: { section: "calls" | "recharges"; access: Access }) {
  const [filter, setFilter] = useState("");
  const [reference, setReference] = useState("");
  const [carrierAccount, setCarrierAccount] = useState("");
  const [customer, setCustomer] = useState("");
  const [period, setPeriod] = useState<CallPeriod>(null);
  const [callSearch, setCallSearch] = useState("");
  const [pageSize, setPageSize] = useState("20");
  const [callPage, setCallPage] = useState(1);
  const [callPagination, setCallPagination] = useState<CallPagination>();
  const [pages, setPages] = useState<string[]>([]);
  const [data, setData] = useState<HistoryPage<CallRecord | Recharge> & { totals?: CallTotals }>();
  const [error, setError] = useState("");
  const [expanded, setExpanded] = useState("");
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [totalsRequested, setTotalsRequested] = useState(false);
  const callTable = useRef<HTMLDivElement>(null);
  const minSeconds = useRef<HTMLInputElement>(null);
  const reconcile = Boolean(carrierAccount || customer || period || callSearch);
  const live = section === "calls" && callPage === 1 && !reconcile;
  const query = new URLSearchParams(callSearch);
  query.set("direction", filter);
  if (carrierAccount) query.set("carrierAccount", carrierAccount);
  if (customer) query.set("accountId", customer);
  if (period && "month" in period) query.set("month", period.month);
  if (period && "startTime" in period) {
    query.set("startTime", period.startTime);
    query.set("endTime", period.endTime);
  }
  const callQuery = query.toString();
  function resetPage() {
    setPages([]);
    setCallPage(1);
    setCallPagination(undefined);
    setTotalsRequested(false);
  }
  useEffect(() => {
    const controller = new AbortController();
    const before = pages.at(-1) ?? "";
    let pending = false;
    if (callTable.current) callTable.current.scrollTop = 0;
    setData(undefined);
    setExpanded("");
    setError("");
    async function load() {
      if (pending || controller.signal.aborted) return;
      pending = true;
      try {
        const result = section === "calls"
          ? await request(`calls?${callQuery}&page=${callPage}&size=${pageSize}${totalsRequested ? "&summary=1" : ""}`, "GET", undefined, controller.signal)
          : await request(`recharges?accountId=${filter}&reference=${encodeURIComponent(reference)}&before=${before}`, "GET", undefined, controller.signal);
        if (!controller.signal.aborted) {
          setData(result);
          if ("pagination" in result) setCallPagination(result.pagination);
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
  }, [section, filter, reference, pages, access, live, callQuery, callPage, pageSize, totalsRequested]);
  const columns = customer ? headings.calls.filter((_, i) => !internalColumns.includes(i)) : headings[section];
  const filterCount = [filter, carrierAccount, customer, pageSize !== "20", query.get("trunkIp"), query.get("minSeconds")].filter(Boolean).length;
  return <section className={"records calls" + (filtersOpen ? " filters-open" : "")}>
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
          {access.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
        </>}
      </select>
      {section === "calls" && <>
        <select aria-label="筛选运营商结算账户" value={carrierAccount} onChange={e => {
          setCarrierAccount(e.target.value);
          if (e.target.value) { setFilter("outbound"); setCustomer(""); }
          resetPage();
        }}>
          <option value="">全部结算账户</option>
          <option value="unassigned">未归属结算账户</option>
          {access.carrierAccounts.map(a => <option key={a.id} value={a.id}>{a.name} · {a.number}</option>)}
        </select>
        <select aria-label="筛选客户账户" value={customer} onChange={e => {
          setCustomer(e.target.value);
          if (e.target.value && carrierAccount) { setCarrierAccount(""); setFilter(""); }
          resetPage();
        }}>
          <option value="">全部客户账户</option>
          {access.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
        </select>
        <select aria-label="每页条数" value={pageSize} onChange={e => { setPageSize(e.target.value); resetPage(); }}>
          {["10", "20", "50", "100"].map(size => <option value={size} key={size}>每页 {size} 条</option>)}
        </select>
        {reconcile && <button type="button" className="row-edit" disabled={totalsRequested} onClick={() => setTotalsRequested(true)}>汇总</button>}
        <CallExports query={callQuery} scope={customer ? "customer" : carrierAccount && carrierAccount !== "unassigned" ? "carrier" : ""} access={access} />
      </>}
      {section === "recharges" && <label className="search"><input type="search" aria-label="查询充值单号"
        placeholder="输入完整充值单号" maxLength={64} value={reference}
        onChange={e => { setReference(e.target.value.trim()); setPages([]); }} /></label>}
      {section === "recharges" && <span>每页 20 条</span>}
    </div>
    {section === "calls" &&
      <form className="tools call-search" aria-label="话单筛选" onSubmit={event => {
        event.preventDefault();
        const search = new URLSearchParams();
        for (const [field, value] of new FormData(event.currentTarget)) {
          const term = String(value).trim();
          if (term) search.set(field, term);
        }
        setCallSearch(search.toString());
        resetPage();
      }} onReset={() => { setCallSearch(""); resetPage(); }}>
        <label><span>主叫</span><input type="search" name="caller" placeholder="如 *30*" maxLength={128} /></label>
        <label><span>被叫</span><input type="search" name="called" placeholder="如 *135*" maxLength={64} /></label>
        <label className="advanced-filter"><span>接通时长 ≥</span><input ref={minSeconds} type="number" name="minSeconds" min="0" max="4294967295" step="1" placeholder="秒" aria-label="最低接通时长（秒）" onInvalid={() => setFiltersOpen(true)} /></label>
        <label className="advanced-filter"><span>中继 IP</span><input type="search" name="trunkIp" placeholder="IPv4 或 IPv6" maxLength={45} /></label>
        <button type="submit" className="button button--primary">查询</button>
        <button type="reset" className="row-edit">清空</button>
      </form>}
    {data?.totals && <ReportTotals totals={data.totals} />}
    {error && <div role="alert">{error}</div>}
    <div className={section === "calls" ? "scroll call-table-scroll" : "scroll"} ref={section === "calls" ? callTable : undefined}
      tabIndex={section === "calls" ? 0 : undefined} role={section === "calls" ? "region" : undefined}
      aria-label={section === "calls" ? "话单列表滚动区" : undefined}>
      <table className={section === "calls" ? "call-list" : "recharge-list"} aria-label={titles[section]}><thead><tr>{columns.map(h => <th key={h} data-label={h}>{h}</th>)}</tr></thead>
        <tbody>{data?.rows.map(row => <Fragment key={row.id}>
          <tr>{cells(row, !!customer).map((cell, i) => <td key={columns[i]} data-label={columns[i]}>{cell}</td>)}
            {"direction" in row && <td data-label="操作"><button type="button" className="row-edit"
              aria-expanded={expanded === row.id} aria-controls={expanded === row.id ? "call-" + row.id : undefined}
              onClick={() => setExpanded(expanded === row.id ? "" : row.id)}>{expanded === row.id ? "收起" : "详情"}</button></td>}
          </tr>
          {"direction" in row && expanded === row.id && <tr className="details-row">
            <td colSpan={columns.length}><CallDetails row={row} customer={!!customer} /></td>
          </tr>}
        </Fragment>)}</tbody>
      </table>
    </div>
    {!error && !data?.rows.length && <div className="empty"><Inbox size={36} />{data ? "暂无符合条件的" + titles[section] : "正在加载…"}</div>}
    {section === "calls" ? callPagination && <CallPages pagination={callPagination} go={setCallPage} /> : <footer><span>第 {pages.length + 1} 页</span>
      <button disabled={!pages.length} onClick={() => setPages(pages.slice(0, -1))} aria-label="上一页"><ChevronLeft size={17} /></button>
      <button disabled={!data?.more} onClick={() => setPages([...pages, data!.rows.at(-1)!.id])} aria-label="下一页"><ChevronRight size={17} /></button>
    </footer>}
  </section>;
}
