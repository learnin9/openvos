import { Button } from "@heroui/react";
import { Maximize, Minimize, Play, RefreshCw, Square, SquareTerminal } from "lucide-react";
import { KeyboardEvent, useCallback, useEffect, useRef, useState } from "react";
import { Access, request, SngrepStatus } from "../lib/access";

const kinds = { carrier: "运营商中继", customer: "客户中继", extension: "话机" };
type Kind = keyof typeof kinds;
type Target = { id: string; kind: Kind; label: string };
const shortcuts = [
  ["ArrowUp", "↑", "上一条"], ["ArrowDown", "↓", "下一条"], ["Enter", "Enter", "流程"],
  ["Escape", "Esc", "返回"], ["p", "P", "暂停"], ["F6", "F6", "原文"], ["F7", "F7", "筛选"],
  ["F5", "F5", "清屏"], ["F1", "F1", "帮助"],
];

// 浏览器只发送按键名称。终端响应、粘贴的文本和 ANSI 控制序列都不会被转发。
function hotkey(e: KeyboardEvent) {
  if (e.altKey || e.metaKey || e.nativeEvent.isComposing) return;
  if (e.ctrlKey) return /^[abdefluw]$/.test(e.key) ? "Ctrl+" + e.key : undefined;
  if (e.shiftKey && e.key === "Tab") return;
  if (/^(Arrow(Up|Down|Left|Right)|Home|End|PageUp|PageDown|Enter|Escape|Tab|Backspace|Delete|F[1-9])$/.test(e.key)) return e.key;
  if (e.key.length === 1 && " 0123456789./:+-@_?<>abcdefghijklmnpqrstuvwxyzACDFHKMQRT".includes(e.key)) return e.key;
}

function LiveTerminal({ target, finish }: { target: Target; finish: (message: string) => void }) {
  const screen = useRef<HTMLDivElement>(null);
  const fullButton = useRef<HTMLButtonElement>(null);
  const socket = useRef<WebSocket | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [connected, setConnected] = useState(false);
  const [hint, setHint] = useState("");

  useEffect(() => {
    const el = screen.current!;
    let disposed = false;
    let cleanup: (() => void) | undefined;
    async function connect() {
      // 终端首次测量列宽前加载等宽字体。字体不可用时沿用 CSS 中的本机回退字体。
      const fontFamily = getComputedStyle(el).fontFamily;
      const [{ Terminal }, { FitAddon }] = await Promise.all([
        import("@xterm/xterm"), import("@xterm/addon-fit"),
        document.fonts.load('14px "JetBrains Mono"').catch(() => undefined),
      ]);
      if (disposed) return;
      const term = new Terminal({
        disableStdin: true, scrollback: 0, minimumContrastRatio: 4.5,
        fontSize: 14, lineHeight: 1.15, fontFamily,
        theme: { background: "#101b29", foreground: "#e0edf5", black: "#101b29", white: "#d6e1eb",
          green: "#6be2af", blue: "#659dfc", red: "#ff8585", yellow: "#f3cc70", cyan: "#73dbe9", magenta: "#c8a1f7" },
      });
      const fit = new FitAddon();
      term.loadAddon(fit);
      term.open(el);
      const url = new URL(`/api/system/sngrep/${target.kind}/${target.id}`, location.href);
      url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
      const ws = new WebSocket(url, "openvos.sngrep.v1");
      socket.current = ws;
      ws.binaryType = "arraybuffer";
      let size = "";
      function resize() {
        const dims = fit.proposeDimensions();
        if (!dims || ws.readyState !== WebSocket.OPEN) return;
        const cols = Math.max(80, Math.min(240, dims.cols));
        const rows = Math.max(24, Math.min(80, dims.rows));
        const value = JSON.stringify({ cols, rows });
        if (size !== value) {
          size = value;
          term.resize(cols, rows);
          ws.send(value);
        }
      }
      const observer = new ResizeObserver(resize);
      observer.observe(el);
      ws.onopen = () => { resize(); el.focus(); };
      ws.onmessage = event => {
        if (disposed || !(event.data instanceof ArrayBuffer)) return;
        setConnected(true);
        term.write(new Uint8Array(event.data));
      };
      ws.onclose = event => {
        if (!disposed) finish(event.reason || "终端连接已关闭，请检查开关、登录状态和 WebSocket 代理。");
      };
      cleanup = () => {
        observer.disconnect();
        ws.close();
        socket.current = null;
        term.dispose();
      };
    }
    void connect().catch(() => { if (!disposed) finish("初始化信令终端失败，请刷新后重试。"); });
    return () => { disposed = true; cleanup?.(); };
  }, [target, finish]);

  function send(key: string) {
    setHint("");
    if (socket.current?.readyState === WebSocket.OPEN) socket.current.send(JSON.stringify({ key }));
  }
  return <div className={expanded ? "signal-shell expanded" : "signal-shell"} role={expanded ? "dialog" : undefined}
    aria-modal={expanded || undefined} aria-label="信令跟踪" onKeyDown={event => {
      if (!expanded || event.key !== "Tab" || event.defaultPrevented) return;
      const last = event.currentTarget.querySelector<HTMLButtonElement>(".signal-keys button:last-child");
      if (event.shiftKey && event.target === fullButton.current) { event.preventDefault(); last?.focus(); }
      if (!event.shiftKey && event.target === last) { event.preventDefault(); fullButton.current?.focus(); }
    }}>
    <header>
      <SquareTerminal size={18} aria-hidden /><b>sngrep</b>
      <span>{kinds[target.kind]} · {target.label}</span>
      <small>{connected ? "实时跟踪中" : "正在连接…"}</small>
      <button ref={fullButton} aria-label={expanded ? "退出全屏" : "全屏显示"} onClick={() => {
        setExpanded(!expanded);
        if (!expanded) screen.current?.focus();
      }}>{expanded ? <Minimize size={17} /> : <Maximize size={17} />}</button>
      <button onClick={() => finish("信令跟踪已停止")}><Square size={13} />停止跟踪</button>
    </header>
    <div className="signal-screen" tabIndex={0} role="application" aria-label="sngrep 实时信令终端，Shift 加 Tab 移出终端"
      ref={screen} onPasteCapture={event => event.preventDefault()}
      onKeyDownCapture={event => {
        if (event.altKey && event.key === "ArrowDown") {
          event.preventDefault();
          event.currentTarget.parentElement?.querySelector<HTMLButtonElement>(".signal-keys button")?.focus();
          return;
        }
        if (event.shiftKey && event.key === "Tab") return;
        const key = hotkey(event);
        if (key) { event.preventDefault(); event.stopPropagation(); send(key); }
        else if (["S", "o", "O", "F10"].includes(event.key)) {
          event.preventDefault(); setHint("网页版已禁用保存文件、列设置和程序配置。");
        }
      }} />
    <div className="signal-keys" aria-label="终端快捷键">
      {shortcuts.map(([key, label, action]) =>
        <button key={key} onClick={() => { send(key); screen.current?.focus(); }}>
          <kbd>{label}</kbd>{action}
        </button>)}
    </div>
    <p role="status">{hint || "流程图中按 F2 查看 SDP，s 压缩流程，t 切换报文预览。Shift + Tab 移出终端，Alt + ↓ 进入快捷键区。文件保存和程序设置已禁用。"}</p>
  </div>;
}

export function SignalConsole({ access, busy, refresh }: { access: Access; busy: boolean; refresh: () => Promise<void> }) {
  const [status, setStatus] = useState<SngrepStatus>();
  const [kind, setKind] = useState<Kind>("carrier");
  const [id, setID] = useState("");
  const [active, setActive] = useState<Target>();
  const objectSelect = useRef<HTMLSelectElement>(null);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try { setStatus(await request("system/sngrep")); setError(""); }
    catch (err) { setError((err as Error).message); setStatus(undefined); }
  }, []);
  useEffect(() => {
    if (active) return;
    if (message) objectSelect.current?.focus();
    void load();
  }, [active, load, message]);
  useEffect(() => {
    if (active || !status?.busy) return;
    const timer = window.setTimeout(load, 2000);
    return () => window.clearTimeout(timer);
  }, [active, status, load]);
  const finish = useCallback((text: string) => {
    setActive(undefined);
    setMessage(text);
  }, []);
  const options = kind === "extension"
    ? access.extensions.map(e => ({ id: e.id, label: e.username + "@" + e.domain + (e.online ? "" : " · 离线"), disabled: !e.online }))
    : access.trunks.filter(t => t.kind === kind).map(t => ({ id: t.id, disabled: false,
      label: t.code + " · " + (t.accessMode === "dynamic" ? t.registerUser + "@" + t.registerDomain : t.gatewayIp + ":" + t.gatewayPort) }));
  const selected = options.find(option => option.id === id && !option.disabled);
  return <section className="signal-console">
    {!active && <div className="records signal-controls">
      <form onSubmit={event => {
        event.preventDefault();
        if (selected && status?.enabled && !status.busy && status.available) {
          setMessage(""); setActive({ kind, id, label: selected.label });
        }
      }}>
        <label>跟踪类型<select value={kind} onChange={event => { setKind(event.target.value as Kind); setID(""); }}>
          {Object.entries(kinds).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </select></label>
        <label>跟踪对象<select ref={objectSelect} value={id} onChange={event => setID(event.target.value)}>
          <option value="">请选择{kinds[kind]}</option>
          {options.map(item => <option key={item.id} value={item.id} disabled={item.disabled}>{item.label}</option>)}
        </select></label>
        <Button type="submit" isDisabled={busy || !status?.enabled || !status.available || !selected || status.busy}>
          <Play size={15} />打开终端
        </Button>
        <Button variant="tertiary" type="button" isDisabled={busy} onPress={() => { void refresh(); void load(); }}>
          <RefreshCw size={15} />刷新
        </Button>
      </form>
      {error && <div role="alert">{error}</div>}
      {message && <p role="status">{message}</p>}
      {status && (!status.enabled ? <p>信令跟踪已关闭。请前往<a href="#settings?tab=sngrep">系统设置</a>启用信令跟踪。</p> :
        !status.available ? <p role="status">信令终端不可用，请检查服务器上的 sngrep 安装和运行权限后刷新。</p> :
        status.busy ? <p>已有终端正在运行，结束后将自动刷新状态。</p> :
        !options.length ? <p role="status">还没有可选对象，请先在接入管理中添加{kinds[kind]}。</p> :
        options.every(item => item.disabled) ? <p role="status">没有在线话机。请等待话机注册后刷新。</p> : null)}
      <p>按对端 IP、端口和协议过滤。共享同一对端的会话可能同时显示。原始报文可能含敏感信息，请妥善保护。</p>
      <p>单次最长 10 分钟，循环保留最近 200 个对话。离开页面即停止，关闭后无法回放。</p>
    </div>}
    {active && <LiveTerminal target={active} finish={finish} />}
  </section>;
}
