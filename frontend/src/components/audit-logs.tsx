import { Inbox } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { AuditEntry, HistoryPage, request } from "../lib/access";
import { reportDates, retentionCutoff } from "../lib/reports";
import { PageControls, PageSizeSelect, defaultPageSize } from "./pagination";
import { RecordScroll } from "./record-scroll";
import { ReportError } from "./report-management";

const resources: Record<string, string> = {
  mappings: "号码变换",
  auth: "登录与密码", accounts: "账户", recharges: "充值", trunks: "中继", extensions: "话机",
  inbound: "呼入路由", outbound: "呼出路由", carrierAccounts: "运营商结算账户", rateGroups: "费率组",
  rates: "费率", "rate-bindings": "费率绑定", calls: "话单", reports: "呼叫报表", system: "系统设置",
};
const actions: Record<string, string> = {
  login: "登录", create: "新增", update: "修改", delete: "删除", query: "查询", export: "导出", test: "测试", restart: "重启",
  schedule: "定时任务", rebuild: "申请重建",
};
const columns = ["时间（北京时间）", "操作人", "来源 IP", "模块", "操作", "操作对象", "结果", "详情"];
const outcomes: Record<string, string> = { success: "成功", failure: "失败", pending: "运行中 / 结果待确认" };
type Filters = { resource: string; action: string; result: string; ip: string; dates: ReturnType<typeof reportDates> | null };
const dateFormatter = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", dateStyle: "medium", timeStyle: "medium", hourCycle: "h23",
});

function TaskTime({ row }: { row: AuditEntry }) {
  const start = new Date(row.createdAt);
  const finish = row.finishedAt ? new Date(row.finishedAt) : null;
  return <div className="task-time">
    <span>开始 {dateFormatter.format(start)}</span>
    {finish ? <><span>结束 {dateFormatter.format(finish)}</span>
      {finish >= start && <small>耗时 {((finish.getTime() - start.getTime()) / 1000).toFixed(3)} 秒</small>}</>
      : row.status !== 0 && <span>结束时间未知</span>}
  </div>;
}

export function AuditLogs({ tasks }: { tasks: boolean }) {
  const [query, setQuery] = useState<Filters>(() => ({
    resource: tasks ? "reports" : "", action: tasks ? "schedule" : "", result: "", ip: "", dates: null,
  }));
  const [draft, setDraft] = useState(query);
  const { dates } = draft;
  const historical = !!dates;
  const [retentionDays, setRetentionDays] = useState<number>();
  const [retentionError, setRetentionError] = useState("");
  const [retry, setRetry] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(defaultPageSize);
  const [data, setData] = useState<HistoryPage<AuditEntry>>();
  const [error, setError] = useState("");
  const results = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!historical) return;
    let active = true;
    setRetentionError("");
    setRetentionDays(undefined);
    request("system/log-settings")
      .then(settings => { if (active) setRetentionDays(settings.retentionDays); })
      .catch(err => { if (active) setRetentionError(err.message); });
    return () => { active = false; };
  }, [historical, retry]);

  useEffect(() => {
    const controller = new AbortController();
    const { dates, ...filters } = query;
    const search = new URLSearchParams();
    for (const [field, value] of Object.entries({ ...filters, ...dates })) {
      if (value) search.set(field, value);
    }
    search.set("page", String(page));
    search.set("size", String(pageSize));
    if (results.current) results.current.scrollTop = 0;
    setData(undefined);
    setError("");
    let timer: number;
    const watch = page === 1 && !dates && query.action === "schedule";
    async function load(initial = false) {
      let refresh = watch;
      try {
        if (!initial && document.hidden) { refresh = true; return; }
        const result = await request(`system/logs?${search}`, "GET", undefined, controller.signal);
        if (controller.signal.aborted) return;
        setData(result);
        setError("");
        refresh ||= result.rows.some(row => row.action === "schedule" && row.status === 0);
      } catch (err) {
        if (!controller.signal.aborted) setError((err as Error).message);
      } finally {
        if (refresh && !controller.signal.aborted) timer = window.setTimeout(load, 5000);
      }
    }
    void load(true);
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [query, page, pageSize]);

  const today = reportDates("今天").endDate;
  const cutoff = retentionDays && retentionCutoff(retentionDays);
  const checking = historical && !retentionDays && !retentionError;
  const dateError = !dates ? "" :
    !dates.startDate || !dates.endDate ? "请选择开始日期和结束日期" :
    dates.startDate > dates.endDate ? "结束日期不能早于开始日期" :
    dates.endDate > today ? "结束日期最晚为北京时间今天" :
    cutoff && dates.startDate < cutoff ? "所选日期超出日志保留期限，请调整开始日期" : "";
  const dirty = draft.resource !== query.resource || draft.action !== query.action || draft.result !== query.result ||
    draft.ip.trim() !== query.ip || dates?.startDate !== query.dates?.startDate || dates?.endDate !== query.dates?.endDate;
  const applied = [query.dates ? query.dates.startDate + " 至 " + query.dates.endDate : "今天",
    resources[query.resource], actions[query.action], outcomes[query.result], query.ip].filter(Boolean).join(" · ");
  return <section className="records record-list audit-logs">
    <form className="tools audit-filters" aria-label="日志筛选" onSubmit={event => {
      event.preventDefault();
      if (checking || dateError) return;
      const next = { ...draft, ip: draft.ip.trim() };
      setDraft(next);
      setQuery(next);
      setPage(1);
    }}>
      <select aria-label="日志日期范围（北京时间）" value={historical ? "history" : "today"}
        onChange={event => setDraft({ ...draft, dates: event.target.value === "history" ? query.dates ?? reportDates("今天") : null })}>
        <option value="today">今天</option>
        <option value="history">历史查询</option>
      </select>
      <select name="resource" aria-label="模块" value={draft.resource} onChange={e => setDraft({ ...draft, resource: e.target.value })}>
        <option value="">全部模块</option>
        {Object.entries(resources).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      <select name="action" aria-label="操作类型" value={draft.action} onChange={e => setDraft({ ...draft, action: e.target.value })}>
        <option value="">全部操作</option>
        {Object.entries(actions).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      <select name="result" aria-label="执行结果" value={draft.result} onChange={e => setDraft({ ...draft, result: e.target.value })}>
        <option value="">全部结果</option>
        {Object.entries(outcomes).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      <input type="search" name="ip" aria-label="来源 IP" placeholder="来源 IP" spellCheck={false}
        value={draft.ip} onChange={e => setDraft({ ...draft, ip: e.target.value })} />
      {dates && <div className="audit-dates">
        <label>开始日期<input type="date" name="startDate" value={dates.startDate} min={cutoff || "1000-01-02"} max={today} required
          aria-describedby="log-range" onChange={e => setDraft({ ...draft, dates: { ...dates, startDate: e.target.value } })} /></label>
        <label>结束日期<input type="date" name="endDate" value={dates.endDate} min={dates.startDate || cutoff || "1000-01-02"} max={today} required
          aria-describedby="log-range" onChange={e => setDraft({ ...draft, dates: { ...dates, endDate: e.target.value } })} /></label>
      </div>}
      <PageSizeSelect size={pageSize} onChange={size => { setPageSize(size); setPage(1); }} />
      <button type="submit" className="button button--primary" disabled={checking || !!dateError}>查询</button>
      {dates && <p id="log-range" className="basis-full col-span-full" role="status">
        {checking ? "正在读取日志保留期限…" : cutoff ? `日志保留 ${retentionDays} 天，按北京时间可查询 ${cutoff} 至 ${today}（含首尾两天）。` :
          "暂时无法确认保留期限，查询结果不含已过期的日志。"}
        {dateError && <strong className="debt">{dateError}</strong>}
        {retentionError && <button type="button" className="row-edit" onClick={() => setRetry(v => v + 1)}>重新读取保留期限</button>}
      </p>}
      {dirty && <div className="report-pending basis-full col-span-full" role="status">
        <span><strong>筛选尚未应用，请点击查询。</strong>上次查询范围为 {applied}</span>
        <button className="row-edit" type="button" onClick={() => setDraft(query)}>撤销修改</button>
      </div>}
    </form>
    {error && <ReportError message={error + (data ? "。当前显示上次读取的结果。" : "")} retry={() => setQuery({ ...query })} />}
    <RecordScroll ref={results} label="系统日志列表滚动区">
      <table className="audit-list" aria-label="系统日志列表">
        <thead><tr>{columns.map(label => <th key={label}>{label}</th>)}</tr></thead>
        <tbody>{data?.rows.map(row => {
          const state = row.status === 0 ? "pending" : row.status >= 200 && row.status < 300 ? "success" : "failure";
          const resource = resources[row.resource] ?? row.resource;
          const targetType = row.resource === "recharges" ? "充值流水" : resource;
          const target = row.targetId
            ? <span title={`${targetType}内部 ID ${row.targetId}`}>{row.targetLabel || `${targetType} #${row.targetId}`}</span>
            : row.targetLabel || "—";
          const task = row.action === "schedule";
          const result = state === "pending" ? (task ? "运行中" : "结果待确认") : state === "success" ? "成功" :
            task ? (row.finishedAt ? "失败" : "已中断") : `失败 · ${row.status}`;
          const values = [task ? <TaskTime row={row} /> : dateFormatter.format(new Date(row.createdAt)), row.operator || "—", row.ip || "—",
            resource, actions[row.action] ?? row.action, target,
            <strong data-result={state}>{result}</strong>, row.detail || "—"];
          return <tr key={row.id}>{values.map((value, index) =>
            <td key={columns[index]} data-label={columns[index]}>{value}</td>)}</tr>;
        })}</tbody>
      </table>
      {!error && !data?.rows.length && <div className="empty" role="status"><Inbox size={36} />
        {!data ? "正在加载…" : dirty ? "上次查询没有匹配的日志" : query.dates ? "所选日期内未查到匹配的保留日志" : "今天没有符合条件的日志"}
      </div>}
    </RecordScroll>
    {data?.pagination && <PageControls pagination={data.pagination} go={setPage} label="系统日志分页" />}
  </section>;
}
