"use client";

import { Button } from "@heroui/react";
import { Menu, Plus, RefreshCw, Route, ChevronRight, LogOut } from "lucide-react";
import { useEffect, useState } from "react";
import { Editor } from "../components/editor";
import { Navigation } from "../components/navigation";
import { Summary } from "../components/summary";
import { Records } from "../components/records";
import { AuthGate } from "../components/auth-gate";
import { Access, Extension, Section, initial, request, titles } from "../lib/access";

const descriptions = {
  accounts: "管理计费账户、付费模式与接入权限",
  extensions: "注册状态来自 OpenSIPS 位置表，停用后已有注册可能保留至过期",
  trunks: "接收和送话分别授权，当前配置尚未发布到 SIP 节点",
  inbound: "按来源运营商和完整 DID 配置目标，尚未发布到 SIP 节点",
  outbound: "按账户、最长前缀和优先级预览出口，尚未发布到 SIP 节点",
};

export default function Home() {
  return <AuthGate>{logout => <Dashboard logout={logout} />}</AuthGate>;
}

function Dashboard({ logout }: { logout: () => void }) {
  const [section, setSection] = useState<Section>("accounts");
  const [menu, setMenu] = useState(false);
  const [editor, setEditor] = useState<Section | "preview" | Extension>();
  const [data, setData] = useState<Access>(initial);
  const [time, setTime] = useState("");
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState("");
  const loaded = Boolean(time);

  async function refresh() {
    setBusy(true);
    try {
      setData(await request("access"));
      setTime(new Date().toLocaleTimeString("zh-CN", { hour12: false }));
      setError("");
    } catch (err) { setError((err as Error).message); }
    finally { setBusy(false); }
  }
  useEffect(() => {
    function navigate() {
      const hash = window.location.hash.slice(1);
      setSection(Object.hasOwn(titles, hash) ? hash as Section : "accounts");
      setEditor(undefined);
    }
    navigate();
    window.addEventListener("hashchange", navigate);
    void refresh();
    return () => window.removeEventListener("hashchange", navigate);
  }, []);

  useEffect(() => {
    if (section !== "extensions" || busy || !loaded) return;
    const controller = new AbortController();
    let checking = false;

    async function checkOnline() {
      if (checking || document.hidden || controller.signal.aborted) return;
      checking = true;
      try {
        const online = new Set(await request("extensions/online", "GET", undefined, controller.signal));
        if (controller.signal.aborted) return;
        setData(current => {
          if (current.extensions.every(e => e.online === online.has(e.id))) return current;
          return { ...current, extensions: current.extensions.map(e => {
            const registered = online.has(e.id);
            return e.online === registered ? e : { ...e, online: registered };
          }) };
        });
      } catch {
        // 暂时无法读取时保留上次状态，下一轮继续查询。
      } finally {
        checking = false;
      }
    }

    void checkOnline();
    const timer = window.setInterval(checkOnline, 1000);
    document.addEventListener("visibilitychange", checkOnline);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", checkOnline);
    };
  }, [section, busy, loaded]);

  async function change(id: string, body: object) {
    setBusy(true);
    try { await request(section + "/" + id, "PATCH", body); await refresh(); }
    catch (err) { setError((err as Error).message); setBusy(false); }
  }
  const route = section === "inbound" || section === "outbound";
  const title = titles[section] + (route ? "" : "管理");
  const editingExtension = typeof editor === "object" ? editor : undefined;
  return <>
    <Navigation section={section} open={menu} close={() => setMenu(false)} />
    <main>
      <div className="bar">
        <button className="mobile" aria-label="打开菜单" onClick={() => setMenu(true)}><Menu size={20} /></button>
        <span>{route ? "路由管理" : "接入管理"}</span><ChevronRight size={15} /><b>{title}</b>
        <small aria-live="polite">{busy ? "正在加载…" : time && "更新于 " + time}</small>
        <button aria-label="刷新数据" title="刷新数据" disabled={busy} onClick={refresh}><RefreshCw size={17} /></button>
        <button aria-label="退出登录" title="退出登录" onClick={logout}><LogOut size={17} /></button>
      </div>
      <div className="workspace">
        <header><div><h1>{title}</h1><p>{descriptions[section]}</p></div>
          <div className="actions">
            {section === "outbound" && <Button variant="tertiary" isDisabled={!time || busy} onPress={() => setEditor("preview")}><Route size={17} />匹配预览</Button>}
            <Button isDisabled={!time || busy} onPress={() => setEditor(section)}><Plus size={18} />新增{titles[section]}</Button>
          </div>
        </header>
        {error && <div role="alert">{error} <button onClick={refresh}>重新加载</button></div>}
        <Summary data={data} loaded={loaded} />
        {time && <Records key={section} section={section} data={data} pending={busy} change={change} editExtension={setEditor} />}
      </div>
    </main>
    {editor && <Editor mode={typeof editor === "string" ? editor : "extensions"} extension={editingExtension}
      data={data} close={() => setEditor(undefined)}
      saved={() => { setEditor(undefined); void refresh(); }} />}
  </>;
}
