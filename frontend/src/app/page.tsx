"use client";

import { Button } from "@heroui/react";
import { Menu, Plus, RefreshCw, Route, ChevronRight, LogOut, Calculator, Link2 } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { Editor, EditItem } from "../components/editor";
import { Navigation, navigationGroup } from "../components/navigation";
import { CallReports } from "../components/call-reports";
import { MappingSummary, Summary } from "../components/summary";
import { Records } from "../components/records";
import { AuthGate } from "../components/auth-gate";
import { HistoryRecords } from "../components/calls";
import { RechargeDialog } from "../components/recharge";
import { RemovalDialog, RemovalTarget } from "../components/removal-dialog";
import { RateEditor, RateMode } from "../components/rate-editor";
import { SystemSettings } from "../components/system-settings";
import { CallMonitor } from "../components/call-monitor";
import { SignalConsole } from "../components/signal-console";
import { AuditLogs } from "../components/audit-logs";
import { Overview } from "../components/overview";
import { ThemeToggle } from "../components/theme-toggle";
import { relatedRecords } from "../lib/record-filters";
import { Access, AccessSection, Section, TrunkOptionsStatus, initial, request, titles, sectionTitle, groupLabel, isReport } from "../lib/access";

type OpenEditor = Exclude<AccessSection, "rates"> | "preview" | EditItem;

const descriptions = {
  accounts: "管理账户余额、欠费额度、付费模式和接入权限。",
  extensions: "注册状态来自 OpenSIPS 位置表，停用后已有注册可能保留至过期",
  trunks: "固定 IP 运营商显示 OPTIONS 探测结果，动态中继显示注册地址和有效期（北京时间）",
  inbound: "按来源运营商和完整 DID 将来话送到话机或客户中继",
  outbound: "按账户、最长被叫前缀与优先级选择出口",
  mappings: "主叫和被叫分别匹配。加删前缀、换区号或开启映射，请配置设备拨号规则。",
  rates: "配置客户销售价和运营商成本价，可试算呼出应收、成本和毛利。",
  carrierAccounts: "管理上家预存款、欠费额度与成本费率。负余额表示待付款，停用后关联中继不再承接新呼出。",
  calls: "",
  recharges: "核对每笔人工充值的金额、入账前后余额和操作员。",
  callMonitor: "",
  sngrep: "选择一个信令对端，在 sngrep 终端中实时查看 SIP 消息和呼叫流程。",
  auditLogs: "",
  settings: "检查服务状态，配置信令跟踪、节点服务、管理员密码和通知通道。",
};

export default function Home() {
  return <AuthGate>{logout => <Dashboard logout={logout} />}</AuthGate>;
}

function currentPage() {
  const [name, query = ""] = window.location.hash.slice(1).split("?");
  const section: Section = Object.hasOwn(titles, name) ? name as Section : "dashboard";
  return { section, query };
}

function usesAccess(section: Section) {
  return section !== "dashboard" && section !== "settings" && section !== "callMonitor" && section !== "auditLogs";
}

function Dashboard({ logout }: { logout: () => void }) {
  const [{ section, query }, setPage] = useState(currentPage);
  const params = new URLSearchParams(query);
  const related = params.get("related");
  const taskLogs = query === "reports";
  const [menu, setMenu] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const closeMenu = useCallback(() => setMenu(false), []);
  const [notice, setNotice] = useState("");
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(""), 2300);
    return () => window.clearTimeout(timer);
  }, [notice]);
  useEffect(() => {
    if (!menu) return;
    const desktop = window.matchMedia("(min-width: 851px)");
    desktop.addEventListener("change", closeMenu);
    return () => {
      desktop.removeEventListener("change", closeMenu);
      menuButton.current?.focus({ preventScroll: true });
    };
  }, [menu, closeMenu]);
  const [editor, setEditor] = useState<OpenEditor>();
  const [rateEditor, setRateEditor] = useState<RateMode>();
  const [recharge, setRecharge] = useState<{ id: string; carrier: boolean }>();
  const [removal, setRemoval] = useState<RemovalTarget>();
  const [groupId, setGroupId] = useState("");
  const [data, setData] = useState<Access>(initial);
  const available = { ...data, accounts: data.accounts.filter(a => !a.closed) };
  const view = relatedRecords(data, section, related);
  const summary = { ...view.data, accounts: available.accounts };
  const [trunkOptions, setTrunkOptions] = useState<TrunkOptionsStatus | null>();
  const [statusFailed, setStatusFailed] = useState(false);
  const accessRequest = useRef<AbortController | null>(null);
  const [time, setTime] = useState("");
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState("");
  const loaded = Boolean(time);
  const savedButton = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (editor || rateEditor || recharge || removal) setNotice("");
  }, [editor, rateEditor, recharge, removal]);
  useEffect(() => {
    // 刷新期间按钮会被暂时禁用。恢复焦点时尊重用户已经选择的新位置。
    if (busy || !savedButton.current) return;
    if (document.activeElement === document.body) savedButton.current.focus({ preventScroll: true });
    savedButton.current = null;
  }, [busy]);

  function saved(button: HTMLElement | null) {
    savedButton.current = button;
    if (rateEditor?.mode === "group" && !rateEditor.group) setGroupId("");
    setNotice(rateEditor ? "费率设置已保存" : "已保存");
    setRateEditor(undefined);
    setEditor(undefined);
    void refresh();
  }

  async function refresh() {
    accessRequest.current?.abort();
    const controller = new AbortController();
    accessRequest.current = controller;
    setBusy(true);
    try {
      const result = await request("access", "GET", undefined, controller.signal);
      if (controller.signal.aborted) return;
      setData(result);
      setTrunkOptions(undefined);
      setTime(new Date().toLocaleTimeString("zh-CN", { hour12: false }));
      setError("");
    } catch (err) {
      if (!controller.signal.aborted) setError((err as Error).message);
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  useEffect(() => {
    let previous: Section | undefined;
    function navigate(event?: HashChangeEvent) {
      const page = currentPage();
      const next = page.section;
      setPage(page);
      document.title = "OpenVOS 系统 · " + sectionTitle(next);
      setMenu(false);
      setNotice("");
      setEditor(undefined);
      setRateEditor(undefined);
      setRecharge(undefined);
      setRemoval(undefined);
      setStatusFailed(false);
      if (event) window.scrollTo(0, 0);
      if (usesAccess(next) && (!previous || !usesAccess(previous) || next === "accounts" || next === "carrierAccounts" || page.query.startsWith("related="))) void refresh();
      previous = next;
    }
    navigate();
    window.addEventListener("hashchange", navigate);
    return () => {
      accessRequest.current?.abort();
      window.removeEventListener("hashchange", navigate);
    };
  }, []);

  useEffect(() => {
    if ((section !== "extensions" && section !== "trunks") || busy || !loaded) return;
    const controller = new AbortController();
    let checking = false;

    async function checkStatus() {
      if (checking || document.hidden || controller.signal.aborted) return;
      checking = true;
      try {
        if (section === "trunks") {
          const status = await request("trunks/options", "GET", undefined, controller.signal);
          if (!controller.signal.aborted) { setTrunkOptions(status); setStatusFailed(false); }
          return;
        }
        const online = new Set(await request("extensions/online", "GET", undefined, controller.signal));
        if (controller.signal.aborted) return;
        setStatusFailed(false);
        setData(current => {
          if (current.extensions.every(e => e.online === online.has(e.id))) return current;
          return { ...current, extensions: current.extensions.map(e => {
            const registered = online.has(e.id);
            return e.online === registered ? e : { ...e, online: registered };
          }) };
        });
      } catch {
        if (!controller.signal.aborted) {
          if (section === "trunks") setTrunkOptions(null);
          setStatusFailed(true);
        }
      } finally {
        checking = false;
      }
    }

    void checkStatus();
    const timer = window.setInterval(checkStatus, 1000);
    document.addEventListener("visibilitychange", checkStatus);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", checkStatus);
    };
  }, [section, busy, loaded]);

  async function change(id: string, body: object) {
    setBusy(true);
    try { await request(section + "/" + id, "PATCH", body); setNotice("设置已更新"); await refresh(); }
    catch (err) { setError((err as Error).message); setBusy(false); }
  }
  const navigation = <Navigation section={section} open={menu} close={closeMenu} />;
  const menuToggle = <button ref={menuButton} className="mobile" aria-label="打开菜单" aria-controls="navigation" aria-expanded={menu} onClick={() => setMenu(true)}><Menu size={20} /></button>;
  if (section === "dashboard") return <>
    {navigation}
    <main inert={menu}><Overview menu={menuToggle} logout={logout} /></main>
  </>;
  const report = isReport(section);
  const history = section === "calls" || section === "recharges";
  const operations = section === "settings" || section === "callMonitor" || section === "sngrep" || section === "auditLogs";
  const title = sectionTitle(section);
  const group = data.rateGroups.find(g => g.id === groupId) ?? data.rateGroups[0];
  const disabled = !loaded || busy;
  return <>
    {navigation}
    <main inert={menu}>
      <div className="bar">
        {menuToggle}
        <span>{navigationGroup(section).name}</span><ChevronRight size={15} /><b>{title}</b>
        <small aria-live="polite">{!operations && (busy ? "正在加载…" : !report && !history && time && "配置更新于 " + time)}</small>
        <ThemeToggle />
        {!operations && <button aria-label="刷新数据" title="刷新数据" disabled={busy} onClick={refresh}><RefreshCw size={17} /></button>}
        <button aria-label="退出登录" title="退出登录" onClick={logout}><LogOut size={17} /><span>退出</span></button>
      </div>
      <div className="workspace">
        <header className="page-heading"><div><div className="page-title"><h1>{title}</h1>
          {loaded && !history && !operations && !report && <Summary section={section} data={summary} offline={statusFailed} />}
        </div>{!report && descriptions[section] && <p>{descriptions[section]}</p>}</div>
          <div className="actions">
            {(section === "outbound" || section === "mappings") && <Button variant="tertiary" isDisabled={disabled} onPress={() => setEditor("preview")}><Route size={17} />{section === "mappings" ? "呼出预览" : "匹配预览"}</Button>}
            {section === "rates" ? <>
              <Button variant="tertiary" isDisabled={disabled} onPress={() => setRateEditor({ mode: "quote" })}><Calculator size={17} />呼出试算</Button>
              <Button variant="tertiary" isDisabled={disabled || !group} onPress={() => setRateEditor({ mode: "binding" })}><Link2 size={17} />绑定费率</Button>
              <Button variant={group ? "tertiary" : "primary"} isDisabled={disabled} onPress={() => setRateEditor({ mode: "group" })}><Plus size={17} />新增费率组</Button>
              {group && <Button isDisabled={disabled} onPress={() => setRateEditor({ mode: "rate" })}><Plus size={17} />新增费率</Button>}
            </> : section === "recharges" ? <>
              <Button variant="tertiary" isDisabled={disabled || !data.carrierAccounts.length} onPress={() => setRecharge({ id: "", carrier: true })}><Plus size={18} />运营商充值</Button>
              <Button isDisabled={disabled || !available.accounts.length} onPress={() => setRecharge({ id: "", carrier: false })}><Plus size={18} />客户充值</Button>
            </> :
              !history && !operations && !report &&
              <Button isDisabled={disabled} onPress={() => setEditor(section)}><Plus size={18} />新增{section === "mappings" ? "号码映射" : titles[section]}</Button>}
          </div>
        </header>
        {error && usesAccess(section) && <div role="alert">{error} <button disabled={busy} onClick={refresh}>重新加载</button></div>}
        {statusFailed && <div className="status-delay" role="status">{section === "trunks" ? "中继" : "话机注册"}状态获取失败，正在自动重试。</div>}
        {usesAccess(section) && !loaded && !error && <div className="records pending-list" role="status">正在加载{title}…</div>}
        {loaded && (section === "rates" ? <section className="records rate-group">
          {group ? <>
            <div className="tools">
              <label htmlFor="rate-group">费率组</label>
              <select id="rate-group" value={group.id} onChange={e => setGroupId(e.target.value)}>
                {data.rateGroups.map(g => <option key={g.id} value={g.id}>{g.kind === "sale" ? "客户销售" : "运营商成本"} · {groupLabel(g)}</option>)}
              </select>
              <button className="row-edit" disabled={busy} onClick={() => setRateEditor({ mode: "group", group })}>编辑费率组</button>
              <span>已直接绑定 {[...available.accounts, ...data.trunks, ...data.carrierAccounts].filter(t => t.rateGroupId === group.id).length} 个账户或中继</span>
            </div>
            <p>{!group.enabled && "当前组已停用，不能参与试算。"}先匹配最长被叫前缀，再匹配最长主叫前缀。留空表示不限。</p>
          </> : <div className="empty">请先新增客户销售费率组和运营商成本费率组，再分别设置费率。</div>}
        </section> : section === "mappings" && <MappingSummary key={query} defaults={view.defaults} data={summary} disabled={disabled} edit={setEditor} />)}
        {report ? loaded && <CallReports key={query} section={section} access={data} initialQuery={query} /> :
         section === "sngrep" ? loaded && <SignalConsole access={data} refresh={refresh} busy={busy} /> :
         section === "settings" ? <SystemSettings key={query} initialTab={query === "tab=sngrep" ? "sngrep" : undefined} /> : section === "callMonitor" ? <CallMonitor /> : section === "auditLogs" ? <AuditLogs key={String(taskLogs)} tasks={taskLogs} /> :
         history ? loaded && <HistoryRecords key={section} section={section} access={data} /> : loaded && (section !== "rates" || group) && <Records key={section === "rates" ? group.id : section + query}
          related={view.label} overviewView={related ? null : params.get("view")} remove={setRemoval} statusFailed={statusFailed}
          recharge={id => setRecharge({ id, carrier: section === "carrierAccounts" })}
          section={section} data={view.data} pending={busy} change={change} trunkOptions={trunkOptions} groupId={group?.id}
          editRate={rate => setRateEditor({mode: "rate", rate})}
          bind={target => setRateEditor({mode: "binding", target})}
          edit={setEditor} />}
      </div>
      {notice && !editor && !rateEditor && !recharge && <div role="status" className="saved-notice">{notice}</div>}
    </main>
    {removal && <RemovalDialog target={removal} onClose={() => setRemoval(undefined)} saved={message => {
      setRemoval(undefined); setNotice(message); void refresh();
    }} />}
    {recharge && <RechargeDialog access={available} initialId={recharge.id} carrier={recharge.carrier}
      close={() => setRecharge(undefined)} saved={() => void refresh()} />}
    {rateEditor && <RateEditor editor={rateEditor} data={available} active={group} close={() => setRateEditor(undefined)} saved={saved} />}
    {editor && <Editor {...(typeof editor === "string" ? { mode: editor, defaults: view.defaults } : editor)}
      data={available} close={() => setEditor(undefined)} saved={saved} quote={preset => setRateEditor({ mode: "quote", preset })} />}
  </>;
}
