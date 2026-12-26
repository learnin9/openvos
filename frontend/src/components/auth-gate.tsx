import { Button } from "@heroui/react";
import { Eye, EyeOff, RefreshCw } from "lucide-react";
import { FormEvent, ReactNode, useEffect, useRef, useState } from "react";
import { Captcha, request, Session } from "../lib/access";
import { useDialog } from "./use-dialog";
import { ThemeToggle } from "./theme-toggle";

type GateProps = { children: (logout: () => void) => ReactNode };
const minPasswordLength = 8;

export function AuthGate({ children }: GateProps) {
  const [session, setSession] = useState<Session | null>();
  const [confirmLogout, setConfirmLogout] = useState(false);
  const [expired, setExpired] = useState(false);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let active = true;
    const expire = () => { setConfirmLogout(false); setExpired(true); setSession(null); };
    window.addEventListener("session-expired", expire);
    request("auth/session").then(s => { if (active) setSession(s); })
      .catch(err => { if (active) setError(err.message); });
    return () => { active = false; window.removeEventListener("session-expired", expire); };
  }, [attempt]);
  async function logout() {
    await request("auth/logout", "POST", {});
    window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
    setConfirmLogout(false);
    setExpired(false);
    setSession(null);
  }
  if (session === undefined && error) return <main className="boot">
    <div className="boot-error" role="alert"><h1>无法检查登录状态</h1><p>{error}</p>
      <Button onPress={() => { setError(""); setAttempt(n => n + 1); }}>重新连接</Button></div>
  </main>;
  if (session === undefined) return <div className="boot" role="status">正在检查登录状态…</div>;
  const askLogout = () => setConfirmLogout(true);
  return <>
    {session && !session.mustChange ? children(askLogout) :
      <Login key={session ? "password" : "login"} change={Boolean(session)}
        expired={expired} success={s => { setExpired(false); setSession(s); }} logout={askLogout} />}
    {confirmLogout && <LogoutConfirm cancel={() => setConfirmLogout(false)} logout={logout} />}
  </>;
}

function LogoutConfirm({ cancel, logout }: { cancel: () => void; logout: () => Promise<void> }) {
  const { dialog, close } = useDialog(cancel);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || dialog.current?.inert) return;
    setBusy(true);
    setError("");
    try { await logout(); }
    catch { setError("退出失败，请检查网络后重试"); setBusy(false); }
  }
  return <dialog ref={dialog} className="compact-dialog logout-dialog" aria-labelledby="logout-title"
    onCancel={event => { event.preventDefault(); if (!busy) close(); }}>
    <form onSubmit={submit}>
      <header><h2 id="logout-title">确定退出登录？</h2></header>
      {error && <div role="alert">{error}</div>}
      <footer>
        <Button type="button" variant="tertiary" isDisabled={busy} onPress={close}>取消</Button>
        <Button type="submit" isDisabled={busy}>{busy ? "正在退出…" : "确认退出"}</Button>
      </footer>
    </form>
  </dialog>;
}

function Login({ change, expired, success, logout }: {
  change: boolean; expired: boolean; success: (value: Session) => void; logout: () => void;
}) {
  const [captcha, setCaptcha] = useState<Captcha>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [visible, setVisible] = useState(false);
  const answer = useRef<HTMLInputElement>(null);
  const serial = useRef(0);

  async function reload() {
    const current = ++serial.current;
    if (answer.current) answer.current.value = "";
    setRefreshing(true);
    setCaptcha(undefined);
    try {
      const image = await request("auth/captcha");
      if (current === serial.current) setCaptcha(image);
    } catch (err) {
      if (current === serial.current) setError((err as Error).message);
    } finally {
      if (current === serial.current) setRefreshing(false);
    }
  }
  useEffect(() => { if (!change) void reload(); }, [change]);

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || (!change && !captcha)) return;
    const fields = new FormData(e.currentTarget);
    const password = String(fields.get("password"));
    if (change && (Array.from(password.trim()).length < minPasswordLength || new TextEncoder().encode(password).length > 72)) {
      setError(`新密码至少 ${minPasswordLength} 个字符，最多 72 字节`);
      return;
    }
    if (change && password !== fields.get("confirm")) {
      setError("两次输入的密码不一致");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const session = change ? await request("auth/password", "POST", { password }) :
        await request("auth/login", "POST", {
          username: fields.get("username"), password, challenge: captcha!.id, answer: fields.get("answer"),
        });
      success(session);
    } catch (err) {
      setError((err as Error).message);
      if (!change) await reload();
    } finally { setBusy(false); }
  }
  return <main className="login-screen">
    <ThemeToggle />
    <div className="login-panel">
      <section className="identity" aria-label="OpenVOS 系统">
        <div className="brand"><img className="brand-mark" src="/openvos-badge.svg" alt="" width="56" height="56" />OpenVOS</div>
        <div className="identity-title">语音虚拟运营商管理系统</div>
        <svg viewBox="0 0 480 340" aria-hidden="true">
          {Array.from({ length: 36 }, (_, i) => <path key={i}
            d={`M -10 ${180 + i * 3} C 100 ${400 - i * 7} 175 ${-180 + i * 14} 310 ${160 + i * 3} S 475 ${345 - i * 9} 510 82`}
            fill="none" stroke="currentColor" strokeWidth="1.25" opacity={0.24 + i / 65} />)}
        </svg>
      </section>
      <form onSubmit={submit} aria-labelledby="login-title">
        <div>
          <h1 id="login-title">{change ? "设置新密码" : "管理员登录"}</h1>
          <p role="status">{change ? `首次登录须修改初始密码。请设置至少 ${minPasswordLength} 个字符的独立密码。` :
            expired ? "登录已失效，请重新登录后核对未完成的操作。" : "请输入管理账号、密码和图片验证码。"}</p>
        </div>
        {!change && <label>账号<input name="username" autoComplete="username" required maxLength={64} /></label>}
        <div className="secret-field">
          <label>{change ? "新密码" : "密码"}
            <input name="password" type={visible ? "text" : "password"} required
              autoComplete={change ? "new-password" : "current-password"} />
          </label>
          <button type="button" aria-label={visible ? "隐藏密码" : "显示密码"} onClick={() => setVisible(!visible)}>
            {visible ? <EyeOff size={18} /> : <Eye size={18} />}
          </button>
        </div>
        {change ? <label>确认新密码<input name="confirm" type="password" autoComplete="new-password" required /></label> :
          <div className="verify">
            <label>验证码<input name="answer" ref={answer} autoComplete="off" required
              inputMode="numeric" pattern="[0-9]{5}" maxLength={5} placeholder="5 位数字" /></label>
            <button type="button" aria-label="更换验证码" title="更换验证码" disabled={busy || refreshing}
              onClick={() => { setError(""); void reload(); }}>
              {captcha ? <img src={captcha.image} alt="五位数字验证码" /> : refreshing ? "加载中…" : "重新获取"}
              <RefreshCw size={16} />
            </button>
          </div>}
        {error && <div role="alert">{error}</div>}
        <Button type="submit" fullWidth isDisabled={busy || (!change && !captcha)}>
          {busy ? "处理中…" : change ? "保存并进入系统" : "登录"}
        </Button>
        {change && <button type="button" disabled={busy} onClick={logout}>退出登录</button>}
      </form>
    </div>
  </main>;
}
