import { Inbox } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { AuditEntry, HistoryPage, request } from "../lib/access";
import { reportDates } from "../lib/reports";
import { PageControls, PageSizeSelect, defaultPageSize } from "./pagination";
import { RecordScroll } from "./record-scroll";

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
  const [query, setQuery] = useState(() => new URLSearchParams(tasks ? "resource=reports&action=schedule" : ""));
  const [historical, setHistorical] = useState(false);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(defaultPageSize);
  const [data, setData] = useState<HistoryPage<AuditEntry>>();
  const [error, setError] = useState("");
  const results = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const controller = new AbortController();
    const search = new URLSearchParams(query);
    search.set("page", String(page));
    search.set("size", String(pageSize));
    if (results.current) results.current.scrollTop = 0;
    setData(undefined);
    setError("");
    let timer: number;
    const watch = page === 1 && !query.has("endDate") && query.get("action") === "schedule";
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

  const today = historical ? reportDates("今天").endDate : "";
  return <section className="records record-list audit-logs">
    <form className="tools audit-filters" aria-label="日志筛选" onSubmit={event => {
      event.preventDefault();
      const search = new URLSearchParams();
      for (const [field, value] of new FormData(event.currentTarget)) {
        const term = String(value).trim();
        if (term) search.set(field, term);
      }
      setQuery(search);
      setPage(1);
    }}>
      <select aria-label="日志日期范围（北京时间）" value={historical ? "history" : "today"}
        onChange={event => setHistorical(event.target.value === "history")}>
        <option value="today">今天</option>
        <option value="history">历史查询</option>
      </select>
      <select name="resource" aria-label="模块" defaultValue={query.get("resource") ?? ""}>
        <option value="">全部模块</option>
        {Object.entries(resources).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      <select name="action" aria-label="操作类型" defaultValue={query.get("action") ?? ""}>
        <option value="">全部操作</option>
        {Object.entries(actions).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      <select name="result" aria-label="执行结果">
        <option value="">全部结果</option><option value="success">成功</option>
        <option value="failure">失败</option><option value="pending">运行中 / 结果待确认</option>
      </select>
      <input type="search" name="ip" aria-label="来源 IP" placeholder="来源 IP" spellCheck={false} />
      {historical && <div className="audit-dates">
        <label>开始日期<input type="date" name="startDate" defaultValue={query.get("startDate") ?? today} max={today} required /></label>
        <label>结束日期<input type="date" name="endDate" defaultValue={query.get("endDate") ?? today} max={today} required /></label>
      </div>}
      <PageSizeSelect size={pageSize} onChange={size => { setPageSize(size); setPage(1); }} />
      <button type="submit" className="button button--primary">查询</button>
    </form>
    {error && <div role="alert">{error}</div>}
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
      {!error && !data?.rows.length && <div className="empty"><Inbox size={36} />{data ? "没有符合条件的日志" : "正在加载…"}</div>}
    </RecordScroll>
    {data?.pagination && <PageControls pagination={data.pagination} go={setPage} label="系统日志分页" />}
  </section>;
}
