import { ArrowUpRight, CircleAlert, CircleCheck, CircleX, Clock3, X } from "lucide-react";
import { useEffect, useState } from "react";
import { CallAnalysis, CallRecord, request, titles } from "../lib/access";
import { callSteps, duration, failureInfo, FlowRow, outcome } from "../lib/call-analysis";
import { money } from "../lib/reports";
import { useDialog } from "./use-dialog";

function time(value: string) {
  return new Date(value).toLocaleString("zh-CN", { hour12: false, timeZone: "Asia/Shanghai" });
}

function settlement(c: CallRecord): FlowRow[] {
  const stage = "费用核对";
  if (c.rejected) return [{ stage, detail: "计入呼叫量和失败数，未计费，不参与对账。" }];
  if (c.pricingIssue) return [{ stage, detail: c.pricingIssue, state: "note" }];
  if (c.direction === "inbound") return [{ stage, detail: "呼入免费" }];
  if (c.endedBy === "cancelled" || c.endedBy === "failed") return [{ stage, detail: "未接通，不扣费" }];
  if (!c.endedAt) return [];
  if (!c.charges) return [{ stage, detail: "暂无核算结果，请核对接听记录和历史费率。", state: "note" }];
  const rows: FlowRow[] = [{ stage: "费用核算", detail:
    "客户应收 " + money(c.charges.sale) + " 元 · 运营商成本 " + money(c.charges.cost) + " 元 · 毛利 " + money(c.charges.profit) + " 元" }];
  if (c.debit) rows.push({ stage: "客户扣费", detail: "已扣 " + money(c.debit.amount) + " 元", at: c.debit.createdAt });
  if (c.carrierDebit) rows.push({ stage: "运营商扣费", detail: "已扣 " + money(c.carrierDebit.amount) + " 元", at: c.carrierDebit.createdAt });
  return rows;
}

function AnalysisContent({ data }: { data: CallAnalysis }) {
  const { record: c, flow, relayedAt } = data;
  const failed = c.endedBy === "failed";
  const reason = failed ? failureInfo(c) : undefined;
  const link = reason?.[2];
  const related = link === "outbound" && c.accountId ? "?related=accounts/" + c.accountId :
    link === "inbound" && data.sourceTrunkId ? "?related=trunks/" + data.sourceTrunkId : "";
  const status = failed ? "stop" : c.answeredAt ? "ok" : "note";
  const Icon = failed ? CircleX : c.answeredAt ? CircleCheck : Clock3;
  const result = failed ? "呼叫失败 · " + outcome(c) : c.answeredAt && c.endedAt
    ? "已接通 · " + duration(c) + " · " + outcome(c) : outcome(c);
  const rows = [...callSteps(data), ...settlement(c)];
  return <>
    <div className="analysis-summary" data-state={status}>
      <Icon size={20} aria-hidden />
      <div>
        <strong>{result}</strong>
        {flow?.problem && <p>{flow.problem}</p>}
        {reason && <p>{reason[1]}{link && <a href={"#" + link + related} target="_blank" rel="noopener">
          查看{titles[link]}<ArrowUpRight size={15} aria-hidden /></a>}</p>}
        {!failed && c.pricingIssue && <p className="debt">计费待核对 · {c.pricingIssue}</p>}
      </div>
    </div>
    <div>
      <div className="analysis-heading"><h3>呼叫流程</h3><span>按业务顺序 · 北京时间</span></div>
      {!flow && <p className="analysis-hint">此话单未保存当时的选路步骤，仅展示已记录的信息。</p>}
      <ol className="analysis-steps">
        {rows.map(({ stage, detail, state, at }, i) => <li key={i} data-state={state}>
          {state === "stop" ? <CircleX size={17} aria-hidden /> : state === "note"
            ? <CircleAlert size={17} aria-hidden /> : <CircleCheck size={17} aria-hidden />}
          <b>{stage}</b><span>{detail}</span>{at && <time dateTime={at}>{time(at)}</time>}
        </li>)}
      </ol>
    </div>
    <div className="analysis-meta">
      {relayedAt && <p>提交转发时间为收到回执的时间，接听以应答记录为准。</p>}
      <p>Call-ID · <code>{c.callId}</code></p>
    </div>
  </>;
}

export function CallAnalysisDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const { dialog, close } = useDialog(onClose);
  const [data, setData] = useState<CallAnalysis>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    request(`calls/${id}/analysis`, "GET", undefined, controller.signal)
      .then(result => { if (!controller.signal.aborted) setData(result); })
      .catch(err => { if (!controller.signal.aborted) setError(err.message); });
    return () => controller.abort();
  }, [id, attempt]);
  function refresh() {
    setData(undefined);
    setError("");
    setAttempt(n => n + 1);
  }
  return <dialog ref={dialog} className="analysis-dialog" aria-labelledby="analysis-title"
    onCancel={event => { event.preventDefault(); close(); }}>
    <header>
      <h2 id="analysis-title">分析结果{data && <small>{data.record.direction === "inbound" ? "呼入" : "呼出"} · {data.record.caller || "—"} → {data.record.called || "—"}</small>}</h2>
      {data && !data.record.endedAt && <button type="button" className="row-edit" onClick={refresh}>刷新结果</button>}
      <button type="button" className="row-edit" aria-label="关闭分析结果" onClick={close}><X size={20} /></button>
    </header>
    <div className="dialog-body">
      {error ? <div role="alert">{error} <button type="button" className="row-edit" onClick={refresh}>重试</button></div>
        : data ? <AnalysisContent data={data} /> : <p role="status">正在读取呼叫流程…</p>}
    </div>
  </dialog>;
}
