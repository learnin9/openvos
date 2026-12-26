import { RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { LiveCalls, request } from "../lib/access";
import { PageControls, PageSizeSelect, defaultPageSize } from "./pagination";
import { RecordScroll } from "./record-scroll";

const timeFormatter = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", timeStyle: "medium", hourCycle: "h23" });
const dateFormatter = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", dateStyle: "medium", timeStyle: "medium", hourCycle: "h23",
});

function partyNumber(uri: string) {
  const number = uri.replace(/^(sips?|tel):/i, "").split(/[@;?]/, 1)[0];
  try { return decodeURIComponent(number) || "—"; }
  catch { return number || "—"; }
}

function elapsed(observedAt: number, value?: string) {
  if (!value) return "—";
  const seconds = Math.max(0, Math.floor((observedAt - Date.parse(value)) / 1000));
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60].map(part => String(part).padStart(2, "0")).join(":");
}

export function CallMonitor() {
  const [snapshot, setSnapshot] = useState<{ data: LiveCalls; observedAt: number; page: number; size: number }>();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(defaultPageSize);
  const [retry, setRetry] = useState(0);
  const [error, setError] = useState("");
  const results = useRef<HTMLDivElement>(null);
  const data = snapshot?.page === page && snapshot.size === pageSize ? snapshot.data : undefined;
  useEffect(() => {
    if (results.current) results.current.scrollTop = 0;
  }, [page, pageSize]);
  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    async function refresh() {
      if (pending || document.hidden) return;
      pending = true;
      try {
        const next = await request(`calls/live?page=${page}&size=${pageSize}`, "GET", undefined, controller.signal);
        if (controller.signal.aborted) return;
        const current = next.pagination?.page ?? page;
        setSnapshot({ data: next, observedAt: Date.now(), page: current, size: pageSize });
        if (current !== page) setPage(current);
        setError("");
      } catch (err) {
        if (!controller.signal.aborted) setError((err as Error).message);
      } finally { pending = false; }
    }
    void refresh();
    const timer = window.setInterval(refresh, 3000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [page, pageSize, retry]);
  const counts = snapshot?.data;
  const total = counts && counts.connected != null && counts.early != null ? counts.connected + counts.early : null;
  return <section className="records record-list live-calls">
    <header className="live-toolbar">
      <dl className="live-counts">
        <div><dt>并发</dt><dd>{total ?? "—"}</dd></div>
        <div><dt>接通</dt><dd>{counts?.connected ?? "—"}</dd></div>
        <div><dt>振铃</dt><dd>{counts?.early ?? "—"}</dd></div>
      </dl>
      <div className="live-update">
        <PageSizeSelect size={pageSize} onChange={size => { setPageSize(size); setPage(1); }} />
        <span role="status" className={error || !snapshot ? "offline" : "online"} title="每 3 秒刷新">
          {error ? snapshot ? "数据延迟" : "连接异常" : snapshot ? "实时" : "连接中"}
        </span>
        <button type="button" className="row-edit" title="刷新通话" aria-label="刷新通话" onClick={() => setRetry(retry + 1)}>
          <RefreshCw size={16} />
        </button>
      </div>
    </header>
    {error && <p className="live-error" role="alert">{error}。{snapshot && "上次成功读取时间为 " + timeFormatter.format(snapshot.observedAt) + "（北京时间）。"}正在自动重试。</p>}
    <RecordScroll ref={results} label="实时呼叫列表滚动区">
      <table aria-label="实时呼叫列表">
        <thead><tr>{["主叫", "被叫", "方向", "状态", "发起时间", "接通时长"].map(label => <th key={label}>{label}</th>)}</tr></thead>
        <tbody>{data?.calls.map(call => <tr key={call.id}>
          <td data-label="主叫" title={call.caller}>{partyNumber(call.caller)}</td>
          <td data-label="被叫" title={call.callee}>{partyNumber(call.callee)}</td>
          <td data-label="方向">{call.direction === "inbound" ? "呼入" : call.direction === "outbound" ? "呼出" : "—"}</td>
          <td data-label="状态"><span className={call.status === "connected" ? "online" : "offline"}>{call.status === "connected" ? "已接通" : "呼叫中"}</span></td>
          <td data-label="发起时间">{call.startedAt
            ? <time dateTime={call.startedAt} title={dateFormatter.format(new Date(call.startedAt)) + " UTC+08:00"}>{timeFormatter.format(new Date(call.startedAt))}</time>
            : "—"}</td>
          <td data-label="接通时长">{elapsed(snapshot?.observedAt ?? 0, call.answeredAt)}</td>
        </tr>)}</tbody>
      </table>
      {!error && !data?.calls.length && <p className="live-empty">{data ? "暂无通话" : "读取中…"}</p>}
    </RecordScroll>
    {data?.pagination && <PageControls pagination={data.pagination} go={setPage} label="实时呼叫分页" />}
  </section>;
}
