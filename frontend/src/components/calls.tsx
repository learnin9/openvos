import { ChevronLeft, ChevronRight, Inbox } from "lucide-react";
import { Fragment, ReactNode, useEffect, useState } from "react";
import { Access, CallRecord, HistoryPage, Recharge, request, titles } from "../lib/access";

const headings = {
  calls: ["呼叫时间", "方向", "主叫号码", "被叫号码", "呼叫结果", "通话时长", "计费", "操作"],
  recharges: ["入账时间", "账户", "充值（元）", "原余额（元）", "入账后（元）", "操作员", "充值单号", "备注"],
};
function date(value?: string | null) {
  return value ? new Date(value).toLocaleString("zh-CN", { hour12: false }) : "—";
}

function outcome(c: CallRecord) {
  if (c.endedBy === "cancelled") return "已取消";
  if (c.endedBy === "failed") return ({ 480: "暂不可用", 486: "忙线", 408: "请求超时" } as Record<number, string>)[c.sipCode] ?? "未接通";
  if (c.endedAt) return c.endedBy === "caller" ? "主叫挂断" : "被叫挂断";
  return c.answeredAt ? "已接听" : "已收到请求";
}

function CallDetails({ row }: { row: CallRecord }) {
  return <dl className="call-details" id={"call-" + row.id}>
    <div><dt>账户</dt><dd>{row.account}</dd></div>
    <div><dt>运营商</dt><dd>{row.carrier}</dd></div>
    <div><dt>路由目标</dt><dd>{row.target}</dd></div>
    <div><dt>接听时间</dt><dd>{date(row.answeredAt)}</dd></div>
    <div><dt>结束时间</dt><dd>{date(row.endedAt)}</dd></div>
    <div><dt>INVITE 响应</dt><dd>{row.sipCode || "—"}</dd></div>
    <div><dt>Call-ID</dt><dd>{row.callId}</dd></div>
  </dl>;
}

function cells(row: CallRecord | Recharge): ReactNode[] {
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
  return [date(row.createdAt), <span key="direction" className={incoming ? "online" : "offline"}>{incoming ? "呼入" : "呼出"}</span>,
    row.caller || "—", row.called, outcome(row), duration, incoming ? "免费" : "待核算"];
}

export function HistoryRecords({ section, access }: { section: "calls" | "recharges"; access: Access }) {
  const [filter, setFilter] = useState("");
  const [reference, setReference] = useState("");
  const [pages, setPages] = useState<string[]>([]);
  const [data, setData] = useState<HistoryPage<CallRecord | Recharge>>();
  const [error, setError] = useState("");
  const [expanded, setExpanded] = useState("");
  const live = section === "calls" && !pages.length;
  useEffect(() => {
    const controller = new AbortController();
    const before = pages.at(-1) ?? "";
    let pending = false;
    setData(undefined);
    setExpanded("");
    setError("");
    async function load() {
      if (pending || controller.signal.aborted) return;
      pending = true;
      try {
        const result = section === "calls"
          ? await request(`calls?direction=${filter}&before=${before}`, "GET", undefined, controller.signal)
          : await request(`recharges?accountId=${filter}&reference=${encodeURIComponent(reference)}&before=${before}`, "GET", undefined, controller.signal);
        if (!controller.signal.aborted) { setData(result); setError(""); }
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
  }, [section, filter, reference, pages, access, live]);
  const columns = headings[section];
  return <section className="records calls">
    <div className="tools">
      <select aria-label={section === "calls" ? "呼叫方向" : "充值账户"} value={filter}
        onChange={e => { setFilter(e.target.value); setPages([]); }}>
        {section === "calls" ? <>
          <option value="">全部方向</option><option value="inbound">呼入</option><option value="outbound">呼出</option>
        </> : <>
          <option value="">全部账户</option>
          {access.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
        </>}
      </select>
      {section === "recharges" && <label className="search"><input type="search" aria-label="查询充值单号"
        placeholder="输入完整充值单号" maxLength={64} value={reference}
        onChange={e => { setReference(e.target.value.trim()); setPages([]); }} /></label>}
      <span>{live ? "每 3 秒自动刷新" : "每页 20 条"}</span>
    </div>
    {error && <div role="alert">{error}</div>}
    <div className="scroll">
      <table aria-label={titles[section]}><thead><tr>{columns.map(h => <th key={h}>{h}</th>)}</tr></thead>
        <tbody>{data?.rows.map(row => <Fragment key={row.id}>
          <tr>{cells(row).map((cell, i) => <td key={columns[i]} data-label={columns[i]}>{cell}</td>)}
            {"direction" in row && <td data-label="操作"><button type="button" className="row-edit"
              aria-expanded={expanded === row.id} aria-controls={expanded === row.id ? "call-" + row.id : undefined}
              onClick={() => setExpanded(expanded === row.id ? "" : row.id)}>{expanded === row.id ? "收起" : "详情"}</button></td>}
          </tr>
          {"direction" in row && expanded === row.id && <tr className="details-row">
            <td colSpan={columns.length}><CallDetails row={row} /></td>
          </tr>}
        </Fragment>)}</tbody>
      </table>
    </div>
    {!error && !data?.rows.length && <div className="empty"><Inbox size={36} />{data ? "暂无符合条件的" + titles[section] : "正在加载…"}</div>}
    <footer><span>第 {pages.length + 1} 页</span>
      <button disabled={!pages.length} onClick={() => setPages(pages.slice(0, -1))} aria-label="上一页"><ChevronLeft size={17} /></button>
      <button disabled={!data?.more} onClick={() => setPages([...pages, data!.rows.at(-1)!.id])} aria-label="下一页"><ChevronRight size={17} /></button>
    </footer>
  </section>;
}
