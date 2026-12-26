import { Download, X } from "lucide-react";
import { useEffect, useState } from "react";
import { useDialog } from "./use-dialog";
import { Access, CallExport, request } from "../lib/access";

export function CallExports({ query, scope, access, dirty }: {
  query: string; scope: "" | "customer" | "carrier"; access: Access; dirty: boolean;
}) {
  const [jobs, setJobs] = useState<CallExport[]>([]);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [listError, setListError] = useState("");
  const [loadingJobs, setLoadingJobs] = useState(false);
  const { dialog, close } = useDialog(() => setOpen(false), open);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    let loading = false;
    setLoadingJobs(true);
    setListError("");
    async function refresh() {
      if (document.hidden || loading) return;
      loading = true;
      try {
        const items = await request("calls/exports", "GET", undefined, controller.signal);
        if (!controller.signal.aborted) { setJobs(items); setListError(""); }
      } catch (err) {
        if (!controller.signal.aborted) setListError((err as Error).message);
      } finally {
        loading = false;
        if (!controller.signal.aborted) setLoadingJobs(false);
      }
    }
    void refresh();
    const timer = window.setInterval(refresh, 3000);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [open]);

  async function submit(format: "csv" | "pdf") {
    if (busy || dirty || !scope) return;
    setBusy(true);
    setError("");
    try {
      const job = await request(`calls/exports?${query}`, "POST", { format });
      setJobs(current => [job, ...current.filter(item => item.id !== job.id)]);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const kind = scope === "customer" ? "客户话单" : "运营商对账单";
  const applied = new URLSearchParams(query);
  const period = applied.get("month") || (applied.has("startTime")
    ? [applied.get("startTime"), applied.get("endTime")].join(" 至 ").replaceAll("T", " ") : "今天");
  const selection = [period + "（北京时间）", applied.get("direction") === "inbound" ? "呼入" : applied.get("direction") === "outbound" ? "呼出" : "全部方向",
    applied.has("caller") && "主叫 " + applied.get("caller"), applied.has("called") && "被叫 " + applied.get("called"),
    applied.has("minSeconds") && "接通 ≥ " + applied.get("minSeconds") + " 秒", applied.has("trunkIp") && "中继 IP " + applied.get("trunkIp")].filter(Boolean).join(" · ");
  function label(job: Pick<CallExport, "scope" | "accountId">) {
    if (job.scope === "customer") {
      const account = access.accounts.find(a => a.id === job.accountId);
      return account ? `${account.code} ${account.name}` : job.accountId;
    }
    const account = access.carrierAccounts.find(a => a.id === job.accountId);
    return account ? `${account.name} ${account.number}` : job.accountId;
  }
  return <>
    <button type="button" className="row-edit export-trigger" aria-haspopup="dialog" onClick={() => { setError(""); setOpen(true); }}>
      <Download size={16} />导出
    </button>
    {open && <dialog ref={dialog} className="export-dialog" aria-labelledby="call-export-title"
      onCancel={event => { event.preventDefault(); close(); }}>
      <header><h2 id="call-export-title">话单导出</h2>
        <button type="button" className="row-edit" aria-label="关闭导出" onClick={close}><X size={18} /></button>
      </header>
      {dirty ? <p role="status">明细条件尚未应用，请返回点击「查询」后再导出。</p> : scope ? <>
        <strong>{kind} · {label({ scope, accountId: applied.get(scope === "customer" ? "accountId" : "carrierAccount")! })}</strong>
        <p>{selection} · 全部匹配记录</p>
        <div className="actions">
          <button type="button" className="row-edit" disabled={busy} onClick={() => void submit("csv")}>导出 CSV</button>
          <button type="button" className="row-edit" disabled={busy} onClick={() => void submit("pdf")}>导出 PDF</button>
        </div>
      </> : <p>选择一个客户账户或运营商结算账户后可导出。</p>}
      {error && <p role="alert">{error}</p>}
      <h3>导出任务</h3>
      {listError && <p role="alert">{listError}。正在重试读取导出任务。</p>}
      <ul className="export-jobs">
        {!jobs.length && !listError && <li>{loadingJobs ? "正在读取导出任务…" : "暂无导出任务"}</li>}
        {jobs.map(job => <li key={job.id}>
          <b>{job.scope === "customer" ? "客户话单" : "运营商对账"} · {label(job)} · {job.period.replace("~", " 至 ")} · {job.format.toUpperCase()}</b>
          <span>{job.state === "queued" ? "排队中" : job.state === "failed" ? job.error :
            job.state === "running" ? `正在生成 · 已处理 ${job.rows} 条` : `已生成 ${job.rows} 条`}</span>
          {job.fileName && <a href={`/api/calls/exports/${job.id}/download`} className="row-edit">下载{job.fileName.endsWith(".zip") ? "分卷 ZIP" : job.format.toUpperCase()}</a>}
        </li>)}
      </ul>
    </dialog>}
  </>;
}
