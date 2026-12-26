import { CalendarClock, ClipboardList, RefreshCw } from "lucide-react";
import { useEffect, useState } from "react";
import { type Access, type ReportStatus, request } from "../lib/access";
import { reportDates } from "../lib/reports";

const formatter = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", dateStyle: "medium", timeStyle: "medium", hourCycle: "h23",
});
export function reportTime(value: string | null) {
  return value ? formatter.format(new Date(value)) : "—";
}

export function reportWarning(status: ReportStatus) {
  if (status.lastError) return status.lastError;
  if (!status.initialized) return "正在初始化，尚无可用汇总";
  if (status.backfill) return `还有 ${status.backfill} 小时待回填，数据尚不完整`;
  if (status.rebuild) return `还有 ${status.rebuild} 小时待核对或重建，数据可能变化`;
  if (!status.checkedAt) return "正在等待首次汇总检查";
  if (status.delayed) return "超过 3 分钟未完成检查，汇总可能延迟";
  return "";
}

export function ReportError({ message, retry }: { message: string; retry: () => void }) {
  return <div className="report-error" role="alert">
    <span>{message}</span>
    <button type="button" onClick={retry}><RefreshCw size={15} />重试</button>
  </div>;
}

export function ReportFreshness({ status }: { status: ReportStatus }) {
  const warning = reportWarning(status);
  return <div className={"report-freshness" + (warning ? " report-warning" : "")} role="status">
    <span>每分钟汇总{status.checkedAt && ` · 已检查至北京时间 ${reportTime(status.checkedAt)} 前`}
      {status.pending > 0 && ` · ${status.pending} 个发起分钟待更新`}</span>
    {warning && <strong>{warning}</strong>}
    <a href="#reportManagement">查看进度</a>
  </div>;
}

export function ReportManagement({ access }: { access: Access }) {
  const [status, setStatus] = useState<ReportStatus>();
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [submitError, setSubmitError] = useState("");
  const [date, setDate] = useState(() => reportDates("昨天").startDate);

  useEffect(() => {
    const controller = new AbortController();
    let timer: number;
    async function refresh() {
      try {
        if (document.hidden) return;
        const data = await request("reports/status", "GET", undefined, controller.signal);
        if (!controller.signal.aborted) { setStatus(data); setError(""); }
      } catch (err) {
        if (!controller.signal.aborted) { setStatus(undefined); setError((err as Error).message); }
      } finally {
        if (!controller.signal.aborted) timer = window.setTimeout(refresh, 10000);
      }
    }
    void refresh();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [access, revision]);

  async function rebuild() {
    setNotice("");
    setSubmitError("");
    setBusy(true);
    try {
      const result = await request("reports/rebuild", "POST", { date });
      setNotice(result.date + " 已加入重建队列，可在定时任务日志中查看执行结果。");
      setRevision(value => value + 1);
    } catch (err) { setSubmitError((err as Error).message); }
    finally { setBusy(false); }
  }

  const warning = status && reportWarning(status);
  return <div className="reports">
    <section className="records report-admin">
      <header><h2><CalendarClock size={18}/>汇总进度</h2>
        <a href="#auditLogs?reports"><ClipboardList size={16}/>定时任务日志</a></header>
      <p>每分钟汇总上一分钟及更早发生变化的话单。每天北京时间 01:00 起核对前一天的话单。此页每 10 秒刷新。</p>
      {error ? <ReportError message={error} retry={() => { setError(""); setRevision(v => v + 1); }} /> :
        !status ? <p role="status">正在读取进度…</p> :
        <>{warning && <p className="report-warning" role="status">{warning}</p>}
          <dl className="report-kpis">
            <div><dt>最近检查截止（不含）</dt><dd>{reportTime(status.checkedAt)}</dd><small>北京时间</small></div>
            <div><dt>最近汇总成功</dt><dd>{reportTime(status.succeededAt)}</dd><small>北京时间，空闲检查除外</small></div>
            <div><dt>待更新的发起分钟</dt><dd>{status.pending}</dd><small>包括当前分钟的变化</small></div>
            <div><dt>待回填小时</dt><dd>{status.backfill}</dd><small>另有 {status.rebuild} 小时待核对或重建</small></div>
          </dl></>}
    </section>
    <form className="records report-admin" onSubmit={event => { event.preventDefault(); void rebuild(); }}>
      <h2>按日期重建</h2>
      <p>按北京时间的呼叫发起日期，从话单和扣款流水重新生成报表。今天只处理已过去的分钟。重建不会重新扣款或调整余额。</p>
      <div className="report-dates">
        <label htmlFor="rebuild-date">报表日期</label>
        <input id="rebuild-date" type="date" min="1000-01-02" max={reportDates("今天").endDate} required
          disabled={busy} value={date} onChange={event => { setDate(event.target.value); setNotice(""); setSubmitError(""); }} />
        <button className="button button--primary" type="submit" disabled={busy}>{busy ? "正在提交…" : "加入重建队列"}</button>
      </div>
      {notice && <p role="status" className="credit">{notice}</p>}
      {submitError && <div role="alert">{submitError}</div>}
    </form>
  </div>;
}
