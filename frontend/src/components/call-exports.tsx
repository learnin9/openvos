import { Download, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Access, CallExport, request } from "../lib/access";

export function CallExports({ query, scope, access }: { query: string; scope: "" | "customer" | "carrier"; access: Access }) {
  const [jobs, setJobs] = useState<CallExport[]>([]);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const dialog = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const element = dialog.current;
    if (!open || !element) return;
    element.showModal();
    const controller = new AbortController();
    let loading = false;
    async function refresh() {
      if (document.hidden || loading) return;
      loading = true;
      try {
        const items = await request("calls/exports", "GET", undefined, controller.signal);
        if (!controller.signal.aborted) setJobs(items);
      } catch (err) {
        if (!controller.signal.aborted) setError((err as Error).message);
      } finally {
        loading = false;
      }
    }
    void refresh();
    const timer = window.setInterval(refresh, 3000);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      element.close();
    };
  }, [open]);

  async function submit(format: "csv" | "pdf") {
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
  function label(job: CallExport) {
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
      onCancel={event => { event.preventDefault(); setOpen(false); }}>
      <header><h2 id="call-export-title">话单导出</h2>
        <button type="button" className="row-edit" aria-label="关闭导出" onClick={() => setOpen(false)}><X size={18} /></button>
      </header>
      {scope ? <>
        <p>按当前查询条件导出{kind}。</p>
        <div className="actions">
          <button type="button" className="row-edit" disabled={busy} onClick={() => void submit("csv")}>导出 CSV</button>
          <button type="button" className="row-edit" disabled={busy} onClick={() => void submit("pdf")}>导出 PDF</button>
        </div>
      </> : <p>选择一个客户账户或运营商结算账户后可导出。</p>}
      {error && <p role="alert">{error}</p>}
      <h3>导出任务</h3>
      <ul className="export-jobs">
        {jobs.length === 0 && <li>暂无导出任务</li>}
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
