import { ArrowDown, ArrowUp, ArrowUpDown, Download, Inbox, Info, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { type Access, type CallRecord, type HistoryPage, type ReportSection, type ReportStatus, reportTitles, request } from "../lib/access";
import { withThousands } from "../lib/dashboard";
import { outcome } from "../lib/call-analysis";
import { failureLabel, labels, metrics, micros, presets, reportCSV, reportDates, totalRows,
  type Metric, type ReportGroup, type ReportRow } from "../lib/reports";
import { CallDetails } from "./calls";
import { CallAnalysisDialog } from "./call-analysis";
import { defaultPageSize, PageControls, PageSizeSelect } from "./pagination";
import { ReportTrend } from "./report-trend";
import { ReportError, ReportFreshness, ReportManagement, reportTime, reportWarning } from "./report-management";
import { useDialog } from "./use-dialog";

type View = Exclude<ReportSection, "reportManagement">;
const groups: Record<View, ReportGroup[]> = {
  traffic: ["hour", "day", "month"], customerReport: ["customer"], carrierReport: ["carrier", "trunk"],
  finance: ["day", "month", "customer", "carrier", "pair"], failures: ["failure"],
};
const names = { hour: "小时", day: "日期", month: "月份", customer: "客户账户", carrier: "结算账户",
  trunk: "运营商中继", pair: "客户 × 结算账户", failure: "失败原因" };
const columns: Record<View, Metric[]> = {
  traffic: ["calls", "answered", "asr", "acd", "minutes", "failed", "ongoing", "review"],
  customerReport: ["calls", "answered", "asr", "acd", "minutes", "saleSeconds", "sale", "cost", "profit", "margin"],
  carrierReport: ["calls", "answered", "asr", "acd", "minutes", "costSeconds", "cost", "carrierDebit"],
  finance: ["calls", "minutes", "saleSeconds", "costSeconds", "sale", "cost", "profit", "margin", "customerDebit", "carrierDebit", "review"],
  failures: ["calls", "share"],
};
const blank = { direction: "", carrierAccount: "", customer: "", trunk: "" };
type Filters = typeof blank & ReturnType<typeof reportDates>;
type Props = { section: View; access: Access };

export function CallReports({ section, access, initialQuery }: { section: ReportSection; access: Access; initialQuery: string }) {
  const [filters, setFilters] = useState<Filters>(() => {
    const params = new URLSearchParams(initialQuery);
    return { ...blank, ...reportDates("今天"), customer: params.get("customer") ?? "", trunk: params.get("trunk") ?? "" };
  });
  if (section === "reportManagement") return <ReportManagement access={access} />;
  return <div className="reports">
    <ReportPanel key={section} section={section} access={access} filters={filters} apply={setFilters}
      losses={section === "carrierReport" && initialQuery === "losses"} />
  </div>;
}

function ReportPanel({ section, access, filters, apply, losses }: Props & { filters: Filters; apply: (f: Filters) => void; losses: boolean }) {
  const [draft, setDraft] = useState(filters);
  const [group, setGroup] = useState<ReportGroup>(() => {
    if (section === "carrierReport" && (losses || filters.trunk)) return "trunk";
    if (section === "traffic" && filters.startDate !== filters.endDate) return "day";
    return groups[section][0];
  });
  const [revision, setRevision] = useState(0);
  const [result, setResult] = useState<{ query: string; rows?: ReportRow[]; status?: ReportStatus; error?: string }>();
  const [advanced, setAdvanced] = useState(false);
  const outbound = section === "carrierReport" || section === "finance";
  const direction = outbound || filters.carrierAccount ? "outbound" : filters.direction;
  const query = new URLSearchParams({ ...filters, direction, group }).toString();
  const { rows, status, error } = result?.query === query ? result : {};
  const warning = status && reportWarning(status);
  const scope = [direction === "inbound" ? "呼入" : direction === "outbound" ? "呼出" : "全部方向",
    filters.customer && "客户 " + filters.customer, filters.carrierAccount === "unassigned" ? "未归属结算账户" :
      filters.carrierAccount && "结算账户 " + (access.carrierAccounts.find(a => a.id === filters.carrierAccount)?.number ?? "#" + filters.carrierAccount),
    filters.trunk && "中继 " + filters.trunk].filter(Boolean).join(" · ");
  const today = reportDates("今天").endDate;
  const dirty = Object.keys(filters).some(k => filters[k as keyof Filters] !== draft[k as keyof Filters]);
  const range = filters.startDate === filters.endDate ? filters.startDate : filters.startDate + " 至 " + filters.endDate;
  const days = 1 + (Date.parse(draft.endDate) - Date.parse(draft.startDate)) / 86400000;
  const dateError = days < 1 ? "结束日期不能早于开始日期" : days > 366 ? "含起止日在内最多查询 366 天，请缩短日期范围" : "";
  const lockedDirection = outbound || !!draft.carrierAccount;
  useEffect(() => {
    const controller = new AbortController();
    setResult(undefined);
    request(`reports/calls?${query}`, "GET", undefined, controller.signal)
      .then(result => { if (!controller.signal.aborted) setResult({ query, ...result }); })
      .catch(err => { if (!controller.signal.aborted) setResult({ query, error: err.message }); });
    return () => controller.abort();
  }, [query, access, revision]);

  function run(next: Filters) {
    setDraft(next);
    apply(next);
    setRevision(v => v + 1);
    if (section === "traffic" && group !== "month" && (next.startDate === next.endDate) !== (filters.startDate === filters.endDate)) {
      setGroup(next.startDate === next.endDate ? "hour" : "day");
    }
  }
  return <>
    <form className={"records report-filters" + (advanced ? " show-all" : "")} aria-label="报表筛选"
      onSubmit={e => { e.preventDefault(); if (!dateError) run(draft); }}>
      <div className="report-dates">
        <strong>北京时间</strong>
        {presets.map(preset => {
          const dates = reportDates(preset);
          return <button type="button" key={preset}
            aria-pressed={dates.startDate === draft.startDate && dates.endDate === draft.endDate}
            onClick={() => run({ ...draft, ...dates })}>{preset}</button>;
        })}
        <div><input type="date" required aria-label="开始日期" value={draft.startDate} min="1000-01-02" max={today}
          onChange={e => setDraft({ ...draft, startDate: e.target.value })} />至
          <input type="date" required aria-label="结束日期" value={draft.endDate} min={draft.startDate} max={today}
            aria-invalid={!!dateError} aria-describedby={dateError ? "report-date-error" : undefined}
            onChange={e => setDraft({ ...draft, endDate: e.target.value })} /></div>
        {dateError && <p id="report-date-error" role="alert">{dateError}</p>}
      </div>
      <div className="report-options">
        <button type="button" className="row-edit filter-toggle" aria-expanded={advanced} onClick={() => setAdvanced(!advanced)}>
          {advanced ? "收起筛选" : "筛选条件"}</button>
        <select aria-label="呼叫方向" disabled={lockedDirection}
          value={lockedDirection ? "outbound" : draft.direction}
          onChange={e => setDraft({ ...draft, direction: e.target.value })}>
          <option value="">全部方向</option><option value="inbound">呼入</option><option value="outbound">{lockedDirection ? "仅呼出" : "呼出"}</option>
        </select>
        <select aria-label="客户账户" value={draft.customer} onChange={e => setDraft({ ...draft, customer: e.target.value })}>
          <option value="">全部客户账户</option>
          {draft.customer && !access.accounts.some(a => a.code === draft.customer) && <option value={draft.customer}>{draft.customer} · 历史编码</option>}
          {access.accounts.map(a => <option key={a.id} value={a.code}>{a.code} · {a.name}{a.closed && "（已注销）"}</option>)}
        </select>
        <select aria-label="运营商结算账户" value={draft.carrierAccount} onChange={e => setDraft({ ...draft, carrierAccount: e.target.value })}>
          <option value="">全部结算账户</option><option value="unassigned">未归属结算账户</option>
          {access.carrierAccounts.map(a => <option key={a.id} value={a.id}>{a.name} · {a.number}</option>)}
        </select>
        <input type="search" aria-label="运营商中继编码" placeholder="运营商中继编码" maxLength={32} list="report-trunks"
          value={draft.trunk} onChange={e => setDraft({ ...draft, trunk: e.target.value })} />
        <datalist id="report-trunks">{access.trunks.filter(t => t.kind === "carrier").map(t => <option key={t.id} value={t.code} />)}</datalist>
        <button className="button button--primary" type="submit" disabled={!!dateError || (!dirty && !rows && !error)}>查询</button>
        <button type="button" className="row-edit" onClick={() => run({ ...blank, ...reportDates("今天") })}>重置</button>
      </div>
    </form>
    {dirty && <div className="report-pending" role="status">
      <span><strong>筛选尚未应用，请点击查询。</strong>上次查询范围为 {range} · {scope}</span>
      <button type="button" className="row-edit" onClick={() => setDraft(filters)}>撤销修改</button>
    </div>}
    <div className="report-mode">
      {!dirty && <span className="report-scope">{scope}</span>}
      {groups[section].length > 1 && <div role="group" aria-label="统计维度">{groups[section].map(key =>
        <button key={key} disabled={dirty} aria-pressed={key === group} onClick={() => setGroup(key)}>按{names[key]}</button>)}</div>}
      <details><summary><Info size={15} />统计口径</summary>
        <p>按北京时间发起日期统计。接入或选路被拒、额度不足、费率校验失败等已记录的呼叫均计入呼叫量、失败数和应答率分母，不计费、不参与对账。</p>
        <p>中继按话单中的编码统计，运营商结算账户按发起时绑定的 ID 归属。</p>
        <p>应答率 = 已应答数 ÷ 呼叫量，含未结束话单。ACD = 有效通话总时长 ÷ 已结束且时间有效的应答数。失败分析只统计明确失败和取消的呼叫。</p>
        <p>收支及运营商报表仅含呼出。应收、核算成本和毛利取自已核算话单，实际扣款取自同一批话单的流水，均不含充值。未绑定上家仍可能有成本。毛利率 = 毛利 ÷ 应收，分母为零显示横线。</p>
        <p>每分钟更新汇总，点击查询可读取最新结果。联查话单展示当前明细，可能与本次汇总有时间差。待核对包括已结束但应答事件缺失、时间异常或呼出核算不完整的记录。报表和 CSV 仅供管理端内部使用。</p>
      </details>
    </div>
    {status && <ReportFreshness status={status} />}
    {error ? !dirty && <ReportError message={error} retry={() => setRevision(v => v + 1)} /> :
      !rows || !status ? <div role="status" className="records report-loading">正在读取汇总…</div> :
      !rows.length ? <div role="status" className="records empty"><Inbox size={32} />
        {warning || status.pending ? "暂未生成匹配的汇总，请稍后重新查询" : "未找到符合条件的话单，请调整日期或筛选条件"}</div> :
      <ReportResults key={query} {...{ rows, section, group, access, query, filters, scope, status, dirty }} losses={losses && group === "trunk"} onTrunks={account => {
        run({ ...filters, carrierAccount: account });
        setGroup("trunk");
      }} />}
  </>;
}

type ResultsProps = Props & { rows: ReportRow[]; status: ReportStatus; group: ReportGroup; query: string; scope: string; filters: Filters; dirty: boolean; losses: boolean; onTrunks: (id: string) => void };

function ReportResults({ rows, status, section, group, access, query, scope, filters, dirty, losses, onTrunks }: ResultsProps) {
  const [sort, setSort] = useState<Metric | "key">(losses ? "profit" : ["hour","day","month"].includes(group) ? "key" : "calls");
  const [desc, setDesc] = useState(sort === "calls");
  const [page, setPage] = useState(1);
  const table = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState(defaultPageSize);
  const [drill, setDrill] = useState<{ title: string; query: string }>();
  const failures = section === "failures";
  const fields: Metric[] = group === "trunk" ? [...columns[section], "profit"] : columns[section];
  const total = useMemo(() => totalRows(rows), [rows]);
  const totals = metrics(total, total.calls);
  const sorted = useMemo(() => {
    const customers = new Map(access.accounts.map(a => [a.code, a.name]));
    const carriers = new Map(access.carrierAccounts.map(a => [a.id, a.name + " · " + a.number]));
    const carrier = (id: string) => id === "unassigned" ? "未归属结算账户" : carriers.get(id) ?? "结算账户 #" + id;
    const customer = (code: string) => customers.has(code) ? code + " · " + customers.get(code) : code || "未知客户";
    function label(row: ReportRow) {
      switch (group) {
        case "customer": return customer(row.key);
        case "carrier": return carrier(row.key);
        case "pair": return customer(row.key) + "\n" + carrier(row.subKey);
        case "failure": return failureLabel(row);
        default: return row.key || "未知中继";
      }
    }
    const compare = new Intl.Collator("zh-CN", { numeric: true }).compare;
    return rows.map(row => ({ row, label: label(row), data: metrics(row, total.calls) })).sort((a,b) => {
      const sign = desc ? -1 : 1;
      if (sort === "key") return sign * compare(a.label, b.label);
      const [x, y] = [a.data[sort], b.data[sort]];
      if (x === "—" || y === "—") return Number(x === "—") - Number(y === "—");
      const diff = micros(x.replace("%", "")) - micros(y.replace("%", ""));
      return sign * (diff > 0n ? 1 : diff < 0n ? -1 : 0);
    });
  }, [access, rows, group, sort, desc, total]);
  const pages = Math.ceil(rows.length / size);
  const visible = sorted.slice((page - 1) * size, page * size);
  function go(next: number) {
    if (table.current) table.current.scrollTop = 0;
    setPage(next);
  }
  function toggleSort(field: typeof sort) {
    setDesc(field === sort ? !desc : field !== "key");
    setSort(field);
    go(1);
  }
  function exportRows() {
    const header = ["开始日期", "结束日期", "筛选范围", names[group], "检查截止（北京时间，不含）", ...fields.map(f => labels[f])];
    const checkedAt = reportTime(status.checkedAt);
    const line = (label: string, data: typeof totals) => [filters.startDate, filters.endDate, scope, label.replace("\n", " / "), checkedAt, ...fields.map(f => data[f])];
    const data = sorted.map(item => line(item.label, item.data));
    data.push(line("合计", totals));
    const url = URL.createObjectURL(new Blob([reportCSV(header, data, 5)], { type: "text/csv;charset=utf-8" }));
    const file = document.createElement("a");
    file.href = url;
    file.download = reportTitles[section] + "-" + filters.startDate + "-" + filters.endDate + ".csv";
    file.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  return <>
    {failures ? <div className="records failure-summary"><strong>失败及取消 {withThousands(totals.calls)} 通</strong>
      <span>共 {rows.length} 类原因，按失败及取消总量计算占比</span></div> :
      <dl className="records report-kpis">
        <div><dt>呼叫量</dt><dd>{withThousands(totals.calls)}</dd><small>已应答 {withThousands(totals.answered)}<span>失败及取消 {withThousands(totals.failed)}</span></small></div>
        <div><dt>应答率 ASR</dt><dd>{totals.asr}</dd><small>平均 {totals.acd} 秒<span>共 {withThousands(totals.minutes)} 分钟</span></small></div>
        <div><dt>客户应收（元）</dt><dd>{withThousands(totals.sale)}</dd><small>核算成本 {withThousands(totals.cost)} 元</small></div>
        <div><dt>毛利（元）</dt><dd className={totals.profit.startsWith("-") ? "debt" : "credit"}>{withThousands(totals.profit)}</dd>
          <small>毛利率 {totals.margin}</small></div>
      </dl>}
    {!failures && (total.review > 0 || total.ongoing > 0) && <p className="report-warning" role="status">
      {(["ongoing", "review"] as const).map(status => total[status] > 0 && <button key={status} disabled={dirty}
        onClick={() => setDrill({ title: labels[status], query: query + "&status=" + status })}>
        {labels[status]} {total[status]} 通</button>)}金额仅汇总已核算话单。</p>}
    {section === "traffic" && status.checkedAt && <ReportTrend rows={rows} group={group} start={filters.startDate}
      end={filters.endDate} checkedAt={status.checkedAt} />}
    <section className="records report-results">
      <header><h2>{names[group]}汇总{fields.includes("cost") && <small>金额单位为元</small>}</h2>
        <PageSizeSelect size={size} onChange={n => { setSize(n); go(1); }} />
        <select aria-label="报表排序" className="report-mobile-sort" value={sort} onChange={e => toggleSort(e.target.value as typeof sort)}>
          <option value="key">{names[group]}</option>{fields.map(f => <option key={f} value={f}>{labels[f]}</option>)}
        </select>
        <button className="report-mobile-sort" aria-label={desc ? "当前降序，切换为升序" : "当前升序，切换为降序"}
          onClick={() => toggleSort(sort)}>{desc ? <ArrowDown size={16}/> : <ArrowUp size={16}/>}</button>
        {dirty ? <small>应用筛选后可导出</small> : reportWarning(status) ? <small>汇总完成后可导出</small> :
          <button className="row-edit" onClick={exportRows}><Download size={16}/>导出 CSV</button>}
      </header>
      <div className="report-table" tabIndex={0} role="region" aria-label="报表结果" ref={table}>
        <table><thead><tr>{(["key", ...fields] as const).map(f =>
          <th key={f} aria-sort={sort !== f ? undefined : desc ? "descending" : "ascending"}>
            <button aria-label={f === "key" ? names[group] : labels[f]} onClick={() => toggleSort(f)}>{f === "key" ? names[group] : labels[f].replace("（元）", "")}
              {sort !== f ? <ArrowUpDown size={12}/> : desc ? <ArrowDown size={12}/> : <ArrowUp size={12}/>}</button>
          </th>)}<th>操作</th></tr></thead>
          <tbody>{visible.map(({ row, label, data }) =>
            <tr key={JSON.stringify([row.key, row.subKey])}>
              <td data-label={names[group]}><div title={label}>{label.split("\n").map((line,i) => <span key={i}>{line}</span>)}</div></td>
              {fields.map(f => <td data-label={labels[f]} key={f} className={data[f].startsWith("-") || (f === "review" && row.review) ? "debt" : ""}>
                {f === "share" && <meter min={0} max={total.calls} value={row.calls} aria-label="失败占比" />}{data[f]}</td>)}
              <td data-label="操作">{group === "carrier" && section === "carrierReport" &&
                <button className="row-edit" disabled={dirty} onClick={() => onTrunks(row.key)}>中继</button>}
                <button className="row-edit" disabled={dirty} onClick={() => setDrill({ title: label.replace("\n", " / "), query: query + "&" +
                  new URLSearchParams({ key: row.key, subKey: row.subKey }) })}>话单</button></td>
            </tr>)}
            <tr className="report-total"><td>合计</td>{fields.map(f => <td key={f} data-label={labels[f]}
              className={totals[f].startsWith("-") ? "debt" : ""}>{totals[f]}</td>)}<td /></tr>
          </tbody>
        </table>
      </div>
      <PageControls pagination={{ page, pages, total: rows.length }} go={go} label="报表分页" />
    </section>
    {drill && <ReportRecords {...drill} onClose={() => setDrill(undefined)} />}
  </>;
}

export function ReportRecords({ title, query, onClose }: { title: string; query: string; onClose: () => void }) {
  const { dialog, close } = useDialog(onClose);
  const [analysisId, setAnalysisId] = useState("");
  const [page, setPage] = useState(1);
  const [data, setData] = useState<HistoryPage<CallRecord>>();
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setData(undefined);
    setError("");
    request(`reports/calls/records?${query}&page=${page}&size=20`, "GET", undefined, controller.signal)
      .then(result => { if (!controller.signal.aborted) setData(result); })
      .catch(err => { if (!controller.signal.aborted) setError(err.message); });
    return () => controller.abort();
  }, [page, query, revision]);
  return <><dialog className="records report-dialog" aria-labelledby="report-drill" ref={dialog} onCancel={e => { e.preventDefault(); close(); }}>
    <header><h2 id="report-drill">{title} · 呼叫记录</h2><button aria-label="关闭" onClick={close}><X size={19} /></button></header>
    <div className="dialog-body" key={page}>
      {error ? <ReportError message={error} retry={() => setRevision(v => v + 1)} /> :
        !data ? <p role="status">正在查询话单…</p> : !data.rows.length ? <p role="status">暂无匹配话单，请刷新报表。</p> :
        data.rows.map(row => <details key={row.id}>
          <summary>{new Date(row.createdAt).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false })}　
            <code>{row.caller || "—"} → {row.called || "—"}　{row.account || "—"}　{row.sipCode || "—"}</code> · {outcome(row)}</summary>
          <button type="button" className="row-edit" aria-haspopup="dialog" onClick={() => setAnalysisId(row.id)}>分析结果</button>
          <CallDetails row={row} customer={false} />
        </details>)}
    </div>
    {data?.pagination && <PageControls pagination={data.pagination} go={setPage} label="报表明细分页" />}
  </dialog>
    {analysisId && <CallAnalysisDialog id={analysisId} onClose={() => setAnalysisId("")} />}
  </>;
}
