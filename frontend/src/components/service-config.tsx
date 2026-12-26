import { Button } from "@heroui/react";
import { TriangleAlert } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ConfigurableService, request, ServiceConfig } from "../lib/access";
import { useDialog } from "./use-dialog";

function Highlight({ content }: { content: string }) {
  return <>{content.split(/(#[^\n]*|^[ \t]*(?:[a-z_-]+(?=[ \t]*=)|\[[a-z_-]+\])|"[^"\n]*"|\b\d+\b)/gm).map((part, i) => {
    if (i % 2 === 0) return part;
    const kind = part.startsWith("#") ? "comment" : /^\s*(?:[a-z_]|\[)/.test(part) ? "key" : "value";
    return <span className={"sip-config-" + kind} key={i}>{part}</span>;
  })}{"\n"}</>;
}

function ConfigChanges({ current, draft }: { current: string; draft: string }) {
  const before = current.split("\n");
  const after = draft.split("\n");
  let start = 0;
  while (start < Math.min(before.length, after.length) && before[start] === after[start]) start++;
  let end = 0;
  while (end < Math.min(before.length, after.length) - start &&
    before[before.length - 1 - end] === after[after.length - 1 - end]) end++;
  return <div className="sip-config-changes">
    <div><strong>当前配置</strong><pre><Highlight content={before.slice(start, before.length - end).join("\n")} /></pre></div>
    <div><strong>待发布草稿</strong><pre><Highlight content={after.slice(start, after.length - end).join("\n")} /></pre></div>
  </div>;
}

function RestartConfirm({ label, current, draft, cancel, publish }: {
  label: string; current: string; draft: string; cancel: () => void; publish: () => void;
}) {
  const { dialog, close } = useDialog(cancel);
  const [calls, setCalls] = useState<{ text: string; risk: boolean }>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    function unavailable() {
      if (!controller.signal.aborted) setCalls({ text: "无法确认当前通话数，请先核实线路情况。", risk: true });
    }
    void request("calls/live?size=10", "GET", undefined, controller.signal).then(result => {
      if (controller.signal.aborted) return;
      if (result.connected === null || result.early === null) return unavailable();
      const risk = result.connected + result.early > 0;
      const time = new Date().toLocaleTimeString("zh-CN", { hour12: false });
      setCalls({ text: `${time} 检测到接通 ${result.connected} 路，振铃 ${result.early} 路。` +
        (risk ? "建议等待通话结束后再重启。" : ""), risk });
    }).catch(unavailable);
    return () => controller.abort();
  }, [attempt]);
  return createPortal(<dialog ref={dialog} className="sip-restart-dialog" aria-labelledby="sip-restart-title"
    aria-describedby="sip-restart-impact"
    onCancel={event => { event.preventDefault(); close(); }}>
    <form onSubmit={event => { event.preventDefault(); if (calls && !dialog.current?.inert) publish(); }}>
      <header><h2 id="sip-restart-title">应用配置并重启 {label}？</h2></header>
      <div className="dialog-body">
        <p id="sip-restart-impact">重启可能中断当前通话。即使测试通过，配置不当仍可能导致 {label} 无法启动。请核对以下变更。</p>
        <div role={calls?.risk ? "alert" : "status"}>
          {calls ? calls.text : "正在读取当前通话数…"}
          {calls && <button type="button" className="row-edit" onClick={() => {
            setCalls(undefined); setAttempt(n => n + 1);
          }}>重新检测</button>}
        </div>
        <ConfigChanges current={current} draft={draft} />
      </div>
      <footer>
        <Button type="button" variant="tertiary" onPress={close}>取消</Button>
        <Button type="submit" isDisabled={!calls} variant={calls?.risk ? "danger" : "primary"}>
          {calls?.risk ? "仍要重启" : "确认重启"}
        </Button>
      </footer>
    </form>
  </dialog>, document.body);
}

export function ServiceConfigPanel({ service }: { service: ConfigurableService }) {
  const media = service === "rtpengine";
  const label = media ? "RTPengine" : "OpenSIPS";
  const path = `system/${service}-config` as const;
  const filename = media ? "/etc/rtpengine/rtpengine.conf" : "/etc/opensips/node.cfg";
  const [current, setCurrent] = useState<ServiceConfig>();
  const [draft, setDraft] = useState("");
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [confirm, setConfirm] = useState(false);
  const highlight = useRef<HTMLPreElement>(null);
  const edited = current?.content !== draft;

  function showConfig(config: ServiceConfig) {
    const content = config.content.replace(/\r\n/g, "\n");
    setCurrent({ ...config, content });
    setDraft(content);
  }

  async function run(label: string, action: () => Promise<void>) {
    if (busy) return;
    setBusy(label);
    setError("");
    setMessage("");
    try { await action(); }
    catch (err) { setError((err as Error).message); }
    finally { setBusy(""); }
  }

  function load() {
    void run("正在读取配置…", async () => {
      setToken("");
      showConfig(await request(path));
    });
  }

  useEffect(load, []);

  function test() {
    if (!current) return;
    setToken("");
    void run("正在测试配置…", async () => {
      const result = await request(`${path}/test`, "POST", { content: draft, revision: current.revision });
      setToken(result.token);
      setMessage(media ? "配置格式和参数测试通过。可以确认重启 RTPengine。" : "完整配置测试通过。可以确认重启 OpenSIPS。");
    });
  }

  function publish() {
    setConfirm(false);
    const tested = token;
    setToken("");
    void run("正在应用配置并重启 " + label + "…", async () => {
      showConfig(await request(`${path}/restart`, "POST", { token: tested }));
      setMessage("配置已生效，" + label + (media ? " NG 接口已响应。" : " 管理接口已响应。"));
    });
  }

  return <section className="records settings-card">
    <header><h2>{label} 配置</h2><small>{filename}</small></header>
    {current && <>
      <div className="sip-config-guide" id={service + "-guide"}>
        <p>{media ? <>
          <strong>通常只需修改 <code>interface</code>。</strong> <code>127.0.0.1</code> 仅供本机测试。直连时填本机媒体网卡 IP，云主机使用 NAT 时填 <code>本机内网IP!公网IP</code>，半角 <code>!</code> 两侧不加空格。
        </> : <>
          <strong>通常只需核对 UDP 和 TCP 的 <code>socket</code>。</strong> <code>as</code> 前是本机监听地址和端口。使用 NAT 时，在 <code>as</code> 后填写本节点的公网 IP 和映射端口。
        </>}</p>
        <p className="sip-config-risk"><TriangleAlert size={16} aria-hidden />
          其他参数建议保持原值，配置错误可能导致 {label} 无法启动。测试配置不会影响当前服务。</p>
      </div>
      <div className="sip-config-editor">
        <pre ref={highlight} aria-hidden="true"><Highlight content={draft} /></pre>
        <textarea aria-label={label + " 配置草稿"} aria-describedby={service + "-guide"} value={draft} wrap="off" spellCheck={false} autoCapitalize="off" autoComplete="off"
          maxLength={media ? 32768 : 4096}
          readOnly={Boolean(busy)}
          onScroll={({ currentTarget }) => {
            if (!highlight.current) return;
            highlight.current.scrollTop = currentTarget.scrollTop;
            highlight.current.scrollLeft = currentTarget.scrollLeft;
          }}
          onChange={event => { setDraft(event.target.value); setToken(""); setMessage(""); setError(""); }} />
      </div>
    </>}
    {error && <div role="alert">{error}</div>}
    {(busy || message) && <p role="status">{busy || message}</p>}
    <div className="actions sip-config-actions">
      {current && <>
        <Button variant="secondary" isDisabled={Boolean(busy) || !edited} onPress={test}>测试配置</Button>
        <Button isDisabled={Boolean(busy) || !edited || !token} onPress={() => setConfirm(true)}>应用并重启</Button>
      </>}
      <Button variant="tertiary" isDisabled={Boolean(busy)} onPress={() => {
        if (!current || !edited || window.confirm("重新加载会丢弃当前草稿，继续吗？")) load();
      }}>重新加载</Button>
    </div>
    {confirm && current && <RestartConfirm label={label} current={current.content} draft={draft} cancel={() => setConfirm(false)} publish={publish} />}
  </section>;
}
