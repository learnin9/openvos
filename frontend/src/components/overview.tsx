import { Activity, Cable, ChevronRight, CircleCheckBig, CircleDollarSign, Clock3,
  ListChecks, LogOut, Maximize, Minimize, Moon, PhoneCall, RefreshCw, Sun, TriangleAlert, UserRoundMinus, Wallet } from "lucide-react";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import type { DashboardData } from "../lib/dashboard";
import { failureName, micros, type ReportRow } from "../lib/reports";
import { ReportRecords } from "./call-reports";
import { reportWarning } from "./report-management";
import { clock, count, readAlerts, readLive, readOverview, readServices, summarize, useSnapshot, yuan, type OverviewTotals } from "./overview-data";
import { CustomerTree, FailureRing, FinanceCard } from "./overview-distribution";
import { OverviewTrend, Spark, Wave } from "./overview-trend";

function Health() {
  const { data, error } = useSnapshot(readServices,15);
  const labels = { opensips: "OpenSIPS", rtpengine: "RTPengine", database: "MariaDB" };
  return <a className="service" href="#settings" title={error ?? "查看服务状态"}>
    {(Object.keys(labels) as (keyof typeof labels)[]).map(key => {
      const ready = data?.[key];
      return <span key={key} className={ready === false ? "negative" : undefined}>
        <i className="dot" style={{ background: ready == null ? "var(--dim)" : ready ? "var(--mint)" : "var(--red)" }}/>
        {labels[key]}{ready == null ? (error ? " 未知" : " …") : ready ? <span className="sr-only">正常</span> : " 异常"}
      </span>;
    })}
  </a>;
}

function LiveMetric() {
  const { data, error } = useSnapshot(readLive,3);
  const total = data?.connected != null && data.early != null ? data.connected + data.early : null;
  return <a className="ov-card metric live" href="#callMonitor" title={error ?? "每 3 秒刷新，点击查看呼叫监控"}>
    <Wave/>
    <span className="label"><i className="dot" data-unavailable={total == null}/>当前并发</span>
    <b key={total} className="num">{total == null ? "—" : count(total)}</b>
    <span className="meta">{!data ? (error ? "实时计数不可用" : "连接中…") :
      <><span>接通 <b>{data.connected == null ? "—" : count(data.connected)}</b></span>
        <span>振铃 <b>{data.early == null ? "—" : count(data.early)}</b></span></>}</span>
  </a>;
}

function Change({ until, change }: { until?: string; change?: string | false }) {
  if (!change) return null;
  const title = "对比今日与昨日 00:00 至 " + until + " 的完整小时";
  return <span className={"delta " + (change.startsWith("-") ? "negative" : "ok")} title={title}>较昨 {change}</span>;
}

function Metrics({ totals }: { totals?: OverviewTotals }) {
  const f = totals?.finance;
  const profit = f && yuan(f.profit);
  return <>
    <LiveMetric/>
    <a className="ov-card metric volume" href="#traffic">
      <span className="label"><PhoneCall size={18}/>今日呼叫量<Change until={totals?.until} change={totals?.callsChange}/></span>
      <b className="num" key={totals?.traffic.calls}>{totals ? count(totals.traffic.calls) : "—"}</b>
      <span className="meta">应答 {totals ? count(totals.traffic.answered) : "—"} 通</span>
      <Spark totals={totals} field="calls"/>
    </a>
    <a className="ov-card metric quality" href="#traffic">
      <span className="label"><Activity size={18}/>应答率 ASR</span>
      <b className="num" key={totals?.asr}>{totals?.asr ?? "—"}</b>
      <span className="meta">平均通话 {totals && totals.acd !== "—" ? totals.acd + " 秒" : "—"}</span>
      <Spark totals={totals} field="rate"/>
    </a>
    <a className="ov-card metric earnings" href="#finance">
      <span className="label"><CircleDollarSign size={18}/>呼出毛利<Change until={totals?.until} change={totals?.profitChange}/></span>
      <b className={"num" + (f && micros(f.profit)<0n ? " negative" : "")} key={profit} title={profit}
        style={profit && profit.length > 12 ? { fontSize: `clamp(15px,${175 / profit.length}cqw,36px)` } : undefined}>
        {profit ? <><span>¥</span>{profit.slice(1)}</> : "—"}
      </b>
      <span className="meta">毛利率 {totals?.margin ?? "—"}</span>
      <Spark totals={totals} field="profit"/>
    </a>
  </>;
}

type Issue = { label: string; detail: string; icon: typeof Cable; tone: "red" | "amber" | "blue"; href?: string };

function Alerts({ data, totals, warning, review }: {
  data?: DashboardData; totals?: OverviewTotals; warning: string; review: () => void;
}) {
  const { data: alerts, error, retry } = useSnapshot(readAlerts,30);
  const issues: Issue[] = [];
  if (alerts?.failed) issues.push({ icon: Cable, tone:"red", href:"#trunks",
    label: alerts.failed + " 条中继探测失败", detail: alerts.trunks.join("、") + " · 出向 OPTIONS 异常" });
  if (alerts?.carriers.length) issues.push({ icon: Wallet, tone:"amber", href:"#carrierAccounts",
    label: alerts.carriers[0].total + " 个运营商账户余额偏低",
    detail: alerts.carriers.map(a => a.name + " " + yuan(a.balance) + "，阈值 " + yuan(a.threshold)).join(" · ") });
  if (alerts?.customers.length) issues.push({ icon: UserRoundMinus, tone:"amber", href:"#accounts",
    label: alerts.customers[0].total + " 个客户账户欠费",
    detail: alerts.customers.map(a => a.code + " · " + a.name + " " + yuan(a.balance)).join("，") });
  if (totals && data?.losses.length) issues.push({ icon: TriangleAlert, tone:"red",
    href:"#carrierReport?losses",
    label: data.losses[0].total + " 条呼出中继毛利为负",
    detail: data.losses.map(t => t.carrier + " " + yuan(t.profit)).join("，") });
  if (totals?.traffic.review) issues.push({ icon: ListChecks, tone:"blue", label: count(totals.traffic.review) + " 通话单待核对",
    detail:"检查应答事件、通话时间与核算结果" });
  const checked = data?.status.checkedAt;
  return <section className="ov-card alerts">
    <div className="heading"><h2 className="inline">待处理事项{issues.length > 0 && <span className="badge">{issues.length} 类</span>}</h2>
      <small>运营与账务</small></div>
    <div className="issues">
      {error && <button className="issue" onClick={retry}><RefreshCw size={16}/>告警读取失败，点击重试</button>}
      {issues.map(({label,detail,icon:Icon,tone,href}) => {
        const content = <><span className="mark" style={{ color:"var(--"+tone+")" }}><Icon size={18}/></span>
          <span><strong>{label}</strong><small>{detail}</small></span><ChevronRight size={16}/></>;
        return href ? <a key={label} className="issue" title={detail} href={href}>{content}</a> :
          <button key={label} className="issue" title={detail} onClick={review}>{content}</button>;
      })}
      {!issues.length && !error && <div className="ov-empty">{!alerts ? "正在检查告警…" : warning || !totals ?
        "当前未发现账户或中继告警，报表待确认" : <><CircleCheckBig size={28} className="ok"/>暂无待处理事项</>}</div>}
      {!!alerts?.unknown && <a className="probe-unknown" href="#trunks">{alerts.unknown} 条出向中继暂无探测结果</a>}
    </div>
    <a className="job" href={warning ? "#reportManagement" : "#auditLogs?reports"}>
      <span className={warning ? "negative inline" : "ok inline"}>{warning ? <TriangleAlert size={16}/> : <CircleCheckBig size={16}/>}
        {warning ? "检查汇总" : totals ? "汇总正常" : checked ? "等待今日汇总" : "读取进度中"}</span>
      <span>{checked && "已检查至 " + clock.format(new Date(checked)) + " 前"} <ChevronRight size={15}/></span>
    </a>
  </section>;
}

function Tools({ logout, dark, toggleTheme }: { logout: () => void; dark: boolean; toggleTheme: () => void }) {
  const [full,setFull] = useState(Boolean(document.fullscreenElement));
  const [failed,setFailed] = useState(false);
  useEffect(() => {
    const update = () => setFull(Boolean(document.fullscreenElement));
    document.addEventListener("fullscreenchange",update);
    return () => document.removeEventListener("fullscreenchange",update);
  },[]);
  async function toggleFull() {
    try {
      setFailed(false);
      if (document.fullscreenElement) await document.exitFullscreen();
      else await document.documentElement.requestFullscreen();
    } catch { setFailed(true); }
  }
  return <div className="inline themes">
    <button className="square" aria-label="深色面板" title="切换深浅主题" aria-pressed={dark} onClick={toggleTheme}>
      {dark ? <Sun size={18}/> : <Moon size={18}/>}</button>
    {document.fullscreenEnabled && <button className="square" aria-label={full ? "退出全屏" : "全屏展示"} title={full ? "退出全屏" : "全屏展示"} onClick={toggleFull}>
      {full ? <Minimize size={18}/> : <Maximize size={18}/>}</button>}
    {failed && <small role="status">全屏不可用</small>}
    <button className="square" aria-label="退出登录" title="退出登录" onClick={logout}><LogOut size={17}/></button>
  </div>;
}

export function Overview({ menu, logout }: { menu: ReactNode; logout: () => void }) {
  const [dark,setDark] = useState(() => {
    try { return localStorage.getItem("openvos-overview-theme") === "dark"; } catch { return false; }
  });
  function toggleTheme() {
    setDark(!dark);
    try { localStorage.setItem("openvos-overview-theme",dark ? "light" : "dark"); } catch { /* 本次访问仍可切换 */ }
  }
  const { data, error, retry } = useSnapshot(readOverview,60);
  const totals = useMemo(() => data && summarize(data),[data]);
  const [drill, setDrill] = useState<{ title: string; query: string }>();
  const warning = error || (data ? reportWarning(data.status) : "");
  const empty = error ? "报表暂时不可用" : data ? "等待可用汇总" : "正在加载…";
  function records(row?: ReportRow) {
    if (!data) return;
    const params = new URLSearchParams({ startDate:data.day, endDate:data.day, group:row ? "failure" : "day" });
    if (row) { params.set("key",row.key); params.set("subKey",row.subKey); }
    else params.set("status","review");
    setDrill({ title:row ? row.key+" · "+failureName(row) : "待核对", query:params.toString() });
  }
  return <div className="overview">
    <div className="ov-page" data-theme={dark ? "dark" : "light"}>
      <header className="spread">
        <div className="heading">{menu}<h1>运营总览</h1></div>
        <div className="toolbar">
          <Health/>
          <small className="inline"><Clock3 size={16}/>北京时间 {data ? data.day.slice(5)+" "+clock.format(new Date(data.observedAt)) : "—"}</small>
          <Tools logout={logout} dark={dark} toggleTheme={toggleTheme}/>
        </div>
      </header>
      {warning && <div className="ov-warning" role="status"><TriangleAlert size={17}/>{warning}
        {error ? <button onClick={retry}>重试</button> : <a href="#reportManagement">查看汇总进度</a>}</div>}
      <div className="ov-grid">
        <Metrics totals={totals}/>
        <OverviewTrend totals={totals} empty={empty}/>
        <Alerts {...{data,totals,warning}} review={() => records()}/>
        <CustomerTree {...{data,totals,empty}}/>
        <FailureRing {...{data,totals,empty}} drill={records}/>
        <FinanceCard {...{totals,empty}}/>
      </div>
      <footer><span>按北京时间发起日统计 · 当前并发每 3 秒刷新 · 报表每分钟更新</span>
        <span>较昨日变化按相同完整小时计算 · 金额单位为元</span></footer>
    </div>
    {drill && <ReportRecords {...drill} onClose={() => setDrill(undefined)}/>}
  </div>;
}
