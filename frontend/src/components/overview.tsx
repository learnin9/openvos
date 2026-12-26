import { Cable, ChevronRight, CircleCheckBig, Clock3, ListChecks, LogOut, Maximize,
  Minimize, Network, Phone, RadioTower, RefreshCw, TriangleAlert, UserRoundMinus, Wallet } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { DashboardData } from "../lib/dashboard";
import { failureLabel, micros, type ReportRow } from "../lib/reports";
import { ReportRecords } from "./call-reports";
import { reportWarning } from "./report-management";
import { count, readAccess, readAlerts, readLive, readOverview, readServices, summarize, useSnapshot, yuan, type OverviewTotals } from "./overview-data";
import { CustomerTree, FailureRing, FinanceCard } from "./overview-distribution";
import { OverviewTrend } from "./overview-trend";
import { OverviewSystem } from "./overview-system";
import { ThemeToggle } from "./theme-toggle";

const timestamp = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
});

function Health() {
  const { data, error } = useSnapshot(readServices,15);
  const labels = { opensips: "OpenSIPS", rtpengine: "RTPengine", database: "MariaDB" };
  return <a className="service" href="#settings" title={error ?? "查看服务状态，每 15 秒刷新"}>
    {error ? <span className="inline negative"><TriangleAlert size={16}/>服务状态读取失败</span> :
      (Object.keys(labels) as (keyof typeof labels)[]).map(key => {
      const ready = data?.[key];
      return <span key={key} className={ready === false ? "negative" : undefined}>
        <i className="dot" style={{ background: ready == null ? "var(--dim)" : ready ? "var(--mint)" : "var(--red)" }}/>
        {labels[key]}{ready == null ? " …" : ready ? <span className="sr-only">正常</span> : " 异常"}
      </span>;
    })}
    <ChevronRight size={14}/>
  </a>;
}

function LiveMetric() {
  const { data, error } = useSnapshot(readLive,3);
  const total = data?.connected != null && data.early != null ? data.connected + data.early : null;
  return <a className="metric live" href="#callMonitor" title={error ?? "每 3 秒刷新，点击查看呼叫监控"}>
    <span className="label"><i className="dot" data-unavailable={total == null}/>当前并发<ChevronRight size={15}/></span>
    <b className="num">{total == null ? "—" : count(total)}</b>
    <span className="meta">{!data ? (error ? "读取失败，自动重试中" : "连接中…") :
      <><span>接通 <b>{data.connected == null ? "—" : count(data.connected)}</b></span>
        <span>振铃 <b>{data.early == null ? "—" : count(data.early)}</b></span>
        {total == null && <span className="unavailable">计数不全</span>}</>}</span>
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
  return <section className="ov-card metrics" aria-label="当前并发和今日运营指标">
    <LiveMetric/>
    <a className="metric" href="#traffic">
      <span className="label">今日呼叫量<ChevronRight size={15}/></span>
      <b className="num">{totals ? count(totals.traffic.calls) : "—"}</b>
      <span className="meta"><span>应答 {totals ? count(totals.traffic.answered) : "—"} 通</span>
        <span>失败及取消 {totals ? count(totals.traffic.failed) : "—"} 通</span>
        <Change until={totals?.until} change={totals?.callsChange}/></span>
    </a>
    <a className="metric" href="#traffic">
      <span className="label">应答率 ASR<ChevronRight size={15}/></span>
      <b className="num">{totals?.asr ?? "—"}</b>
      <span className="meta">平均通话 {totals && totals.acd !== "—" ? totals.acd + " 秒" : "—"}</span>
    </a>
    <a className="metric" href="#finance">
      <span className="label">呼出毛利<ChevronRight size={15}/></span>
      <b className={"num" + (f && micros(f.profit)<0n ? " negative" : "")} title={profit}
        style={profit && profit.length > 8 ? { fontSize: `clamp(1rem,${175 / profit.length}cqw,1em)` } : undefined}>
        {profit ?? "—"}
      </b>
      <span className="meta"><span>毛利率 {totals?.margin ?? "—"}</span>
        <Change until={totals?.until} change={totals?.profitChange}/></span>
    </a>
  </section>;
}

function AccessCards() {
  const { data, error, retry, retrying } = useSnapshot(readAccess, 15);
  const breakdown = (total: number, dynamic: number) => `固定 IP ${count(total - dynamic)} · 动态 ${count(dynamic)}`;
  const cards = [
    { label: "已注册分机", href: "#extensions?view=registered", icon: Phone, value: data?.registeredExtensions,
      detail: data && `共配置 ${count(data.extensions)} 部分机` },
    { label: "已注册中继", href: "#trunks?view=registered", icon: Cable, value: data?.registeredTrunks,
      detail: data && `共配置 ${count(data.dynamicCustomers + data.dynamicCarriers)} 条动态中继` },
    { label: "下级客户中继", href: "#trunks?view=customer", icon: Network, value: data?.customerTrunks,
      detail: data && breakdown(data.customerTrunks, data.dynamicCustomers) },
    { label: "运营商中继", href: "#trunks?view=carrier", icon: RadioTower, value: data?.carrierTrunks,
      detail: data && breakdown(data.carrierTrunks, data.dynamicCarriers) },
  ];
  return <section className="access-cards" aria-label="分机与中继，每 15 秒刷新">
    {cards.map(({ label, href, icon: Icon, value, detail }) =>
      <a className="ov-card access-card" href={href} key={href}>
        <span className="inline"><Icon size={17} aria-hidden />{label}</span>
        <b>{value == null ? "—" : count(value)}</b>
        <small>{value != null ? detail : error ? "读取失败" : data ? "注册状态暂不可用" : "正在读取…"}</small>
        <ChevronRight size={16} aria-hidden />
      </a>)}
    {error && <div className="ov-warning" role="status"><TriangleAlert size={16} />分机与中继数据读取失败，{error}
      <button onClick={retry} aria-disabled={retrying}>{retrying ? "正在重试…" : "重试"}</button></div>}
  </section>;
}

type Issue = { label: string; detail: string; icon: typeof Cable; tone: "red" | "amber" | "blue"; href?: string };

function Alerts({ data, totals, warning, review }: {
  data?: DashboardData; totals?: OverviewTotals; warning: string; review: () => void;
}) {
  const { data: alerts, error, retry, retrying } = useSnapshot(readAlerts,30);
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
  if (totals?.traffic.review) issues.push({ icon: ListChecks, tone:"blue", label: count(totals.traffic.review) + " 条话单待核对",
    detail:"检查应答事件、通话时间与核算结果" });
  const checked = data?.status.checkedAt;
  const pending = data?.status.pending;
  const ready = !warning && !pending && !!totals;
  const progress = warning ? "查看汇总进度" : pending ? count(pending) + " 个发起分钟待更新" :
    totals ? "汇总正常" : checked ? "等待今日汇总" : "读取进度中…";
  return <section className="ov-card alerts">
    <div className="heading"><h2 className="inline">待处理事项{issues.length > 0 && <span className="badge">{issues.length} 类</span>}</h2>
      <small>余额与中继每 30 秒刷新</small></div>
    <div className="issues">
      {error && <button className="issue negative" onClick={retry} aria-disabled={retrying} title={error}>
        <RefreshCw size={16}/>{retrying ? "正在重试…" : "告警读取失败，重试"}</button>}
      {issues.map(({label,detail,icon:Icon,tone,href}) => {
        const content = <><span className="mark" style={{ color:"var(--"+tone+")" }}><Icon size={18}/></span>
          <span><strong>{label}</strong><small>{detail}</small></span><ChevronRight size={16}/></>;
        return href ? <a key={href} className="issue" title={detail} href={href}>{content}</a> :
          <button key="review" className="issue" title={detail} aria-haspopup="dialog" onClick={review}>{content}</button>;
      })}
      {!issues.length && !error && !alerts?.unknown && <div className="ov-empty">{!alerts ? "正在检查告警…" : !ready ?
        "暂无余额或中继告警，报表待确认" : <><CircleCheckBig size={22} className="ok"/>暂无待处理事项</>}</div>}
      {!!alerts?.unknown && <a className="probe-unknown inline" href="#trunks"><Clock3 size={16}/>
        {alerts.unknown} 条出向中继暂无探测结果<ChevronRight size={15}/></a>}
    </div>
    <a className="job" href={warning ? "#reportManagement" : "#auditLogs?reports"}>
      <span className={warning ? "unavailable inline" : ready ? "ok inline" : "inline"}>
        {warning ? <TriangleAlert size={16}/> : ready ? <CircleCheckBig size={16}/> : <Clock3 size={16}/>}
        {progress}</span>
      <span>{checked && "已检查至 " + timestamp.format(new Date(checked)) + " 前"} <ChevronRight size={15}/></span>
    </a>
  </section>;
}

function Tools({ logout }: { logout: () => void }) {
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
    <ThemeToggle />
    {document.fullscreenEnabled && <button aria-label={full ? "退出全屏" : "全屏展示"} title={full ? "退出全屏" : "全屏展示"} onClick={toggleFull}>
      {full ? <Minimize size={18}/> : <Maximize size={18}/>}</button>}
    {failed && <small role="status">全屏不可用</small>}
    <button aria-label="退出登录" title="退出登录" onClick={logout}><LogOut size={17}/></button>
  </div>;
}

export function Overview({ menu, logout }: { menu: ReactNode; logout: () => void }) {
  const page = useRef<HTMLDivElement>(null);
  const { data, error, retry, retrying } = useSnapshot(readOverview,60);
  const totals = useMemo(() => data && summarize(data),[data]);
  const [drill, setDrill] = useState<{ title: string; query: string }>();
  const warning = error ? "报表读取失败，" + error : data ? reportWarning(data.status) : "";
  const empty = error ? "报表暂时不可用" : data ? "等待可用汇总" : "正在加载…";
  useEffect(() => {
    if (!page.current || typeof IntersectionObserver === "undefined") return;
    const cards = page.current.querySelectorAll<HTMLElement>(
      ".ov-grid > :is(.trend, .alerts, .lower), .sys-heading, .sys-grid > .sys-card",
    );
    const viewportBottom = document.documentElement.clientHeight;
    // 首屏直接显示。下方的区块首次进入视口时淡入，刷新数据时不重播。
    const upcoming = [...cards].filter(card => card.getBoundingClientRect().top >= viewportBottom);
    const observer = new IntersectionObserver(entries => {
      for (const { target, isIntersecting } of entries) {
        if (!isIntersecting) continue;
        (target as HTMLElement).dataset.overviewEntry = "shown";
        observer.unobserve(target);
      }
    });
    for (const card of upcoming) {
      card.dataset.overviewEntry = "pending";
      observer.observe(card);
    }
    return () => {
      observer.disconnect();
      for (const card of upcoming) delete card.dataset.overviewEntry;
    };
  }, []);
  function records(row?: ReportRow) {
    if (!data) return;
    const params = new URLSearchParams({ startDate:data.day, endDate:data.day, group:row ? "failure" : "day" });
    if (row) { params.set("key",row.key); params.set("subKey",row.subKey); }
    else params.set("status","review");
    setDrill({ title:row ? failureLabel(row) : "待核对", query:params.toString() });
  }
  return <div className="overview">
    <div className="ov-page" ref={page}>
      <header className="spread">
        <div className="heading">{menu}<h1>运营总览</h1></div>
        <div className="toolbar">
          <Health/>
          <small className="inline"><Clock3 size={16}/>报表读取于 {data ?
            <time dateTime={data.observedAt}>{timestamp.format(new Date(data.observedAt))}（北京时间）</time> : "—"}</small>
        </div>
        <Tools logout={logout}/>
      </header>
      {warning && <div className="ov-warning" role="status"><TriangleAlert size={17}/>{warning}
        {error ? <button onClick={retry} aria-disabled={retrying}>{retrying ? "正在重试…" : "重试"}</button> :
          <a href="#reportManagement">查看汇总进度</a>}</div>}
      <div className="ov-grid">
        <Metrics totals={totals}/>
        <AccessCards/>
        <OverviewTrend totals={totals} empty={empty}/>
        <Alerts {...{data,totals,warning}} review={() => records()}/>
        <CustomerTree {...{data,totals,empty}}/>
        <FailureRing {...{data,totals,empty}} drill={records}/>
        <FinanceCard {...{totals,empty}}/>
      </div>
      <footer><span>按北京时间发起日统计 · 并发每 3 秒刷新 · 分机与中继每 15 秒刷新 · 报表每分钟更新</span>
        <span>较昨日变化按相同完整小时计算 · 金额单位为元</span></footer>
      <OverviewSystem/>
    </div>
    {drill && <ReportRecords {...drill} onClose={() => setDrill(undefined)}/>}
  </div>;
}
