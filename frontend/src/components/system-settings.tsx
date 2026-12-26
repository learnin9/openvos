import { Button, Tabs } from "@heroui/react";
import { FormEvent, useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { NotificationSettings, request, ServiceStatus, SngrepStatus } from "../lib/access";
import { retentionCutoff } from "../lib/reports";
import { OpenSIPSMemoryPanel } from "./opensips-memory";
import { ServiceConfigPanel } from "./service-config";
import { useDialog } from "./use-dialog";

function useSubmit() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  async function run(action: () => Promise<void>, done: string) {
    if (busy) return;
    setBusy(true);
    setError("");
    setMessage("");
    try { await action(); setMessage(done); }
    catch (err) { setError((err as Error).message); }
    finally { setBusy(false); }
  }
  return { busy, error, message, run };
}

function Feedback({ error, message }: { error: string; message: string }) {
  return error ? <div role="alert">{error}</div> : message ? <p role="status">{message}</p> : null;
}

function StatusPanel() {
  const [status, setStatus] = useState<ServiceStatus>();
  const [statusError, setStatusError] = useState("");
  const [loading, setLoading] = useState(true);
  const [checkedAt, setCheckedAt] = useState("");
  async function refresh() {
    setLoading(true);
    setStatusError("");
    try { setStatus(await request("system/status")); }
    catch (err) { setStatus(undefined); setStatusError((err as Error).message); }
    finally { setLoading(false); setCheckedAt(new Date().toLocaleTimeString("zh-CN", { hour12: false })); }
  }
  useEffect(() => { void refresh(); }, []);
  const labels = { opensips: "OpenSIPS", rtpengine: "RTPengine", database: "MariaDB" } as const;
  return <section className="records settings-card">
    <header><h2>服务状态</h2><Button variant="tertiary" isDisabled={loading} onPress={refresh}>重新检测</Button>
      {!loading && <small>检测于 {checkedAt}</small>}</header>
    <dl className="service-status">
      {(Object.keys(labels) as (keyof ServiceStatus)[]).map(key => <div key={key}>
        <dt>{labels[key]}</dt>
        <dd><span className={status?.[key] ? "online" : "offline"}>{loading ? "检测中" : status ? status[key] ? "正常" : "无响应" : "无法检测"}</span></dd>
      </div>)}
    </dl>
    {statusError && <div role="alert">{statusError}</div>}
  </section>;
}

function SignalSettings() {
  const [status, setStatus] = useState<SngrepStatus>();
  const state = useSubmit();
  const load = async () => setStatus(await request("system/sngrep"));
  useEffect(() => { void state.run(load, ""); }, []);
  return <section className="records settings-card">
    <header><h2>实时信令跟踪</h2>
      <button type="button" className="toggle" role="switch" aria-label="启用实时信令跟踪"
        aria-checked={!!status?.enabled} disabled={state.busy || !status || (!status.available && !status.enabled)}
        onClick={() => void state.run(async () => {
          await request("system/sngrep", "PUT", { enabled: !status?.enabled });
          await load();
        }, status?.enabled ? "已关闭，现有终端已停止" : "已允许打开信令终端")}>
        <span />{status?.enabled ? "已启用" : "已关闭"}
      </button>
      <button className="row-edit" disabled={state.busy} onClick={() => void state.run(load, "")}>刷新状态</button>
    </header>
    <p>启用后，在「信令跟踪」选择一个运营商中继、客户中继或在线话机，再打开终端。仅启用开关不会抓取报文。</p>
    <p>一次仅允许一个终端，最长运行 10 分钟。关闭开关会立即停止跟踪，管理端重启后开关恢复关闭。</p>
    {status && !status.available && <div role="alert">未检测到可用的 sngrep 或 prlimit，请检查 Debian 软件包和可执行文件权限。</div>}
    <Feedback {...state} />
    {status?.enabled && <a className="row-edit" href="#sngrep">前往信令跟踪 →</a>}
  </section>;
}

function AdminPassword() {
  const state = useSubmit();
  function change(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const body = new FormData(form);
    const password = String(body.get("password"));
    void state.run(async () => {
      if (password !== body.get("confirm")) throw new Error("两次输入的新密码不一致");
      await request("auth/password", "POST", { currentPassword: body.get("currentPassword"), password });
      form.reset();
    }, "密码已修改，其他登录会话已失效");
  }
  return <section className="records settings-card">
    <h2>修改 admin 密码</h2>
    <form className="password-settings" onSubmit={change}>
      <label>当前密码<input name="currentPassword" type="password" autoComplete="current-password" required /></label>
      <label>新密码<input name="password" type="password" autoComplete="new-password" minLength={8} placeholder="至少 8 位" required /></label>
      <label>确认新密码<input name="confirm" type="password" autoComplete="new-password" minLength={8} required /></label>
      <Feedback {...state} />
      <div className="actions"><Button type="submit" isDisabled={state.busy}>保存密码</Button></div>
    </form>
  </section>;
}

function RetentionConfirm({ current, days, cancel, save }: {
  current: number; days: number; cancel: () => void; save: () => void;
}) {
  const { dialog, close } = useDialog(cancel);
  return createPortal(<dialog ref={dialog} aria-labelledby="retention-title" aria-describedby="retention-impact"
    onCancel={event => { event.preventDefault(); close(); }}>
    <form onSubmit={event => { event.preventDefault(); if (!dialog.current?.inert) save(); }}>
      <header><h2 id="retention-title">缩短系统日志保留期限？</h2></header>
      <div className="dialog-body" id="retention-impact">
        <strong>保留期限将从 {current} 天缩短为 {days} 天。</strong>
        <p>按北京时间计算，保存后将无法查询 {retentionCutoff(days)} 之前的日志。后台会永久删除这些日志，请先备份需要保留的记录。</p>
      </div>
      <footer>
        <Button type="button" variant="tertiary" onPress={close}>取消</Button>
        <Button type="submit" variant="danger">确认缩短</Button>
      </footer>
    </form>
  </dialog>, document.body);
}

function LogSettings() {
  const [retentionDays, setRetentionDays] = useState<number>();
  const [pendingDays, setPendingDays] = useState<number>();
  const load = useSubmit();
  const save = useSubmit();
  function refresh() {
    void load.run(async () => setRetentionDays((await request("system/log-settings")).retentionDays), "");
  }
  function update(days: number) {
    setPendingDays(undefined);
    void save.run(async () => {
      await request("system/log-settings", "PUT", { retentionDays: days });
      setRetentionDays(days);
    }, `系统日志保留期限已设为 ${days} 天`);
  }
  useEffect(refresh, []);
  return <section className="records settings-card">
    <h2>系统日志保留</h2>
    <p>按北京时间计算，保留天数包含今天。缩短保留期限后，过期日志会在后台永久清理。</p>
    {retentionDays === undefined
      ? <>{load.error
        ? <div role="alert">{load.error} <button className="row-edit" onClick={refresh}>重新加载</button></div>
        : <p role="status">正在加载系统参数…</p>}</>
      : <form onSubmit={event => {
        event.preventDefault();
        const days = Number(new FormData(event.currentTarget).get("retentionDays"));
        if (days < retentionDays) setPendingDays(days);
        else update(days);
      }}>
        <label>保留天数<input name="retentionDays" type="number" min={1} max={3650} step={1}
          defaultValue={retentionDays} readOnly={save.busy} required /></label>
        <Feedback {...save} />
        <div className="actions"><Button type="submit" isDisabled={save.busy}>{save.busy ? "正在保存…" : "保存"}</Button></div>
      </form>}
    {pendingDays !== undefined && retentionDays !== undefined && <RetentionConfirm current={retentionDays} days={pendingDays}
      cancel={() => setPendingDays(undefined)} save={() => update(pendingDays)} />}
  </section>;
}

function SMTPPanel({ settings, refresh }: { settings: NotificationSettings["smtp"]; refresh: () => Promise<void> }) {
  const save = useSubmit();
  const test = useSubmit();
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const fields = new FormData(form);
    void save.run(async () => {
      await request("system/smtp", "PUT", {
        host: fields.get("host"), port: Number(fields.get("port")), mode: fields.get("mode"), from: fields.get("from"),
        username: fields.get("username"), password: fields.get("password"), clearPassword: fields.has("clearPassword"),
      });
      (form.elements.namedItem("password") as HTMLInputElement).value = "";
      const clear = form.elements.namedItem("clearPassword");
      if (clear instanceof HTMLInputElement) clear.checked = false;
      await refresh();
    }, "SMTP 配置已保存");
  }
  return <section className="records settings-card">
    <h2>SMTP 邮件</h2>
    <form className="smtp-settings" onSubmit={submit}>
      <div className="settings-fields smtp-server">
        <label>SMTP 主机<input name="host" defaultValue={settings.host} placeholder="smtp.example.com" maxLength={253} required /></label>
        <label>端口<input name="port" type="number" min={1} max={65535} defaultValue={settings.port} required /></label>
        <label>连接加密<select name="mode" defaultValue={settings.mode}>
          <option value="starttls">STARTTLS</option><option value="tls">SSL/TLS</option></select></label>
      </div>
      <label>发件邮箱<input name="from" type="email" defaultValue={settings.from} maxLength={254} required /></label>
      <div className="settings-fields">
        <label>SMTP 账号<input name="username" defaultValue={settings.username} maxLength={254} autoComplete="off" /></label>
        <label>SMTP 密码或授权码<input name="password" type="password" maxLength={1024} autoComplete="new-password"
          placeholder={settings.passwordSet ? "已设置，留空沿用" : undefined} /></label>
      </div>
      {settings.passwordSet && <label className="check"><input name="clearPassword" type="checkbox" />清除已保存的密码</label>}
      <Feedback {...save} />
      <div className="actions"><Button type="submit" isDisabled={save.busy}>保存 SMTP 配置</Button></div>
    </form>
    <form className="settings-test" onSubmit={event => {
      event.preventDefault();
      const to = new FormData(event.currentTarget).get("to");
      void test.run(() => request("system/smtp/test", "POST", { to }), "SMTP 服务器已接受测试邮件");
    }}>
      <label>测试收件邮箱<input type="email" name="to" maxLength={254} placeholder="使用已保存的 SMTP 配置" required /></label>
      <div className="actions"><Button type="submit" variant="secondary" isDisabled={test.busy || save.busy || !settings.host}>发送测试邮件</Button></div>
      <Feedback {...test} />
    </form>
  </section>;
}

function WeComPanel({ settings, refresh }: { settings: NotificationSettings["wecom"]; refresh: () => Promise<void> }) {
  const save = useSubmit();
  return <section className="records settings-card">
    <h2>企业微信机器人</h2>
    <form onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      const body = new FormData(form);
      void save.run(async () => {
        await request("system/wecom", "PUT", {
          enabled: body.has("enabled"), webhook: body.get("webhook"), clear: body.has("clear"),
        });
        (form.elements.namedItem("webhook") as HTMLInputElement).value = "";
        const clear = form.elements.namedItem("clear");
        if (clear instanceof HTMLInputElement) clear.checked = false;
        await refresh();
      }, "企业微信配置已保存");
    }}>
      <label>机器人 Webhook 地址<input name="webhook" type="password" autoComplete="new-password" maxLength={512}
        placeholder={settings.configured ? "已配置，留空沿用" : "粘贴企业微信群机器人的 Webhook 地址"} /></label>
      <label className="check"><input name="enabled" type="checkbox" defaultChecked={settings.enabled} />启用余额告警</label>
      {settings.configured && <label className="check"><input name="clear" type="checkbox" />清除已配置的地址</label>}
      <p>通话扣费使客户余额转为负数，或使运营商余额降至设定阈值以下时，向机器人所在群发送通知。</p>
      <Feedback {...save} />
      <div className="actions"><Button type="submit" isDisabled={save.busy}>保存机器人配置</Button></div>
    </form>
  </section>;
}

export function SystemSettings({ initialTab }: { initialTab?: "sngrep" }) {
  const [configVisited, setConfigVisited] = useState<string[]>([]);
  const [settings, setSettings] = useState<NotificationSettings>();
  const [error, setError] = useState("");
  async function refresh() {
    setSettings(await request("system/notifications"));
    setError("");
  }
  function load() { void refresh().catch(err => setError((err as Error).message)); }
  useEffect(load, []);
  const unavailable = error
    ? <div role="alert">{error} <button onClick={load}>重新加载</button></div>
    : <p role="status">正在加载通知设置…</p>;
  return <Tabs className="settings-tabs" variant="secondary" defaultSelectedKey={initialTab ?? "status"}
    onSelectionChange={key => {
      if (key === "opensips-config" || key === "rtpengine-config") {
        setConfigVisited(visited => visited.includes(key) ? visited : [...visited, key]);
      }
    }}>
    <Tabs.ListContainer className="settings-tab-scroll">
      <Tabs.List aria-label="系统设置类别">
        <Tabs.Tab id="status">服务状态<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="sngrep">信令跟踪<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="opensips-config">OpenSIPS 配置<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="rtpengine-config">RTPengine 配置<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="password">管理员密码<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="parameters">系统参数<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="smtp">SMTP 邮件<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="wecom">企业微信<Tabs.Indicator /></Tabs.Tab>
        <Tabs.Tab id="sms">短信通道<Tabs.Indicator /></Tabs.Tab>
      </Tabs.List>
    </Tabs.ListContainer>
    <Tabs.Panel id="status"><StatusPanel /></Tabs.Panel>
    <Tabs.Panel id="sngrep"><SignalSettings /></Tabs.Panel>
    <Tabs.Panel id="opensips-config" shouldForceMount>{configVisited.includes("opensips-config") && <>
      <OpenSIPSMemoryPanel />
      <ServiceConfigPanel service="opensips" />
    </>}</Tabs.Panel>
    <Tabs.Panel id="rtpengine-config" shouldForceMount>{configVisited.includes("rtpengine-config") && <ServiceConfigPanel service="rtpengine" />}</Tabs.Panel>
    <Tabs.Panel id="password"><AdminPassword /></Tabs.Panel>
    <Tabs.Panel id="parameters"><LogSettings /></Tabs.Panel>
    <Tabs.Panel id="smtp" shouldForceMount>{settings ? <SMTPPanel settings={settings.smtp} refresh={refresh} /> : unavailable}</Tabs.Panel>
    <Tabs.Panel id="wecom" shouldForceMount>{settings ? <WeComPanel settings={settings.wecom} refresh={refresh} /> : unavailable}</Tabs.Panel>
    <Tabs.Panel id="sms"><section className="records settings-card"><h2>短信通道</h2><p>待接入</p></section></Tabs.Panel>
  </Tabs>;
}
