import { Button } from "@heroui/react";
import { X } from "lucide-react";
import { FormEvent, useEffect, useRef, useState } from "react";
import { Access, Extension, Match, Section, Trunk, request, titles } from "../lib/access";

type Mode = Section | "preview";

function randomSIPPassword() {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
  let password: string;
  do {
    const bytes = crypto.getRandomValues(new Uint8Array(20));
    password = Array.from(bytes, byte => alphabet[byte % alphabet.length]).join("");
  } while (!/[A-Z]/.test(password) || !/[a-z]/.test(password) || !/[0-9]/.test(password) || !/[-_]/.test(password));
  return password;
}

function ExtensionPassword({ editing }: { editing: boolean }) {
  const input = useRef<HTMLInputElement>(null);
  const [password, setPassword] = useState("");
  const [feedback, setFeedback] = useState("");

  function generate() {
    setPassword(randomSIPPassword());
    setFeedback("已生成新密码");
  }

  async function copy() {
    if (!password) return;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(password);
      } else {
        // 直接通过 HTTP 打开的管理端也需要支持复制。
        const field = input.current!;
        const buffer = document.createElement("textarea");
        buffer.value = password;
        buffer.readOnly = true;
        buffer.style.cssText = "position:fixed;top:0;left:0;opacity:0;pointer-events:none";
        const active = document.activeElement;
        field.closest("dialog")!.append(buffer);
        try {
          buffer.select();
          if (!document.execCommand("copy")) throw new Error("复制失败");
        } finally {
          buffer.remove();
          if (active instanceof HTMLElement) active.focus();
        }
      }
      setFeedback("已复制");
    } catch {
      setFeedback("复制失败，请检查浏览器剪贴板权限");
    }
  }

  return <div className="extension-password">
    <label>{editing ? "新注册密码" : "注册密码"}
      <input ref={input} name="password" type="password" autoComplete="new-password" required={!editing}
        minLength={12} maxLength={128} value={password}
        onChange={e => { setPassword(e.target.value); setFeedback(""); }} />
    </label>
    <div className="password-actions">
      <Button type="button" variant="tertiary" onPress={generate}>随机复杂密码</Button>
      <Button type="button" variant="tertiary" isDisabled={!password} onPress={copy}>复制</Button>
      <span role="status">{feedback}</span>
    </div>
  </div>;
}

function Endpoint({ name, label, trunk, hidden = false }: {
  name: "source" | "gateway"; label: string; trunk?: Trunk; hidden?: boolean;
}) {
  return <fieldset hidden={hidden} disabled={hidden}><legend>{label}</legend>
    <div className="endpoint">
      <input aria-label={label + " IP"} placeholder="IP 地址" required name={name + "Ip"} defaultValue={trunk?.[`${name}Ip`]} />
      <input aria-label={label + "端口"} type="number" min={1} max={65535} required
        name={name + "Port"} defaultValue={trunk?.[`${name}Port`] ?? 5060} />
      <select aria-label={label + "协议"} name={name + "Proto"} defaultValue={trunk?.[`${name}Proto`] ?? "udp"}>
        <option value="udp">UDP</option><option value="tcp">TCP</option>
      </select>
    </div>
  </fieldset>;
}

function TrunkEndpoints({ trunk }: { trunk?: Trunk }) {
  const [separateSource, setSeparateSource] = useState(Boolean(trunk &&
    (trunk.sourceIp !== trunk.gatewayIp || trunk.sourcePort !== trunk.gatewayPort || trunk.sourceProto !== trunk.gatewayProto)));
  return <>
    <Endpoint name="gateway" label="对端地址" trunk={trunk} />
    <label className="check"><input type="checkbox" checked={separateSource}
      onChange={e => setSeparateSource(e.target.checked)} />高级设置：单独指定来话来源</label>
    <Endpoint name="source" label="来话来源" trunk={trunk} hidden={!separateSource} />
  </>;
}

function Fields({ mode, data, extension, trunk }: { mode: Mode; data: Access; extension?: Extension; trunk?: Trunk }) {
  const [account, setAccount] = useState(extension?.accountId ?? trunk?.accountId ?? "");
  const [customer, setCustomer] = useState(trunk?.kind === "customer");
  const [phone, setPhone] = useState(true);
  const carriers = data.trunks.filter(t => t.kind === "carrier");
  const digits = { pattern: "[0-9]+", maxLength: 64, inputMode: "numeric" as const, required: true };
  return <>
    {mode === "accounts" && <>
      <label>账户编码<input name="code" placeholder="字母、数字、点、横线或下划线" required pattern="[a-zA-Z0-9_.\-]+" maxLength={64} /></label>
      <label>账户名称<input name="name" required maxLength={128} /></label>
      <label>付费模式<select name="billingMode"><option value="prepaid">预付费</option><option value="postpaid">后付费</option></select></label>
      <p>当前仅记录付费模式，尚未启用扣费。</p>
    </>}
    {mode === "trunks" && <>
      <label>中继编码<input name="code" required maxLength={32} pattern="[a-zA-Z0-9_.\-]+" defaultValue={trunk?.code} /></label>
      <label>中继角色<select name="kind" defaultValue={trunk?.kind ?? "carrier"}
        onChange={e => setCustomer(e.target.value === "customer")}>
        <option value="carrier">运营商中继</option><option value="customer">客户中继</option>
      </select></label>
    </>}
    {mode !== "accounts" && (mode !== "trunks" || customer) &&
      <label>所属账户<select name="accountId" required value={account} onChange={e => setAccount(e.target.value)}>
        <option value="">{data.accounts.length ? "请选择账户" : "请先创建账户"}</option>
        {data.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
      </select></label>}
    {mode === "extensions" && <>
      <label>话机号码<input name="username" defaultValue={extension?.username} autoComplete="off" {...digits} /></label>
      <label>SIP 域名<input name="domain" defaultValue={extension?.domain} required placeholder="sip.example.com" maxLength={64} /></label>
      <ExtensionPassword editing={Boolean(extension)} />
      {extension ? <p>仅修改所属账户或启停状态时可留空。修改号码或域名需要填写注册密码。</p> :
        <p>保存后无法查看密码原文，注册需要账户和话机均已启用。</p>}
    </>}
    {mode === "trunks" && <>
      <TrunkEndpoints trunk={trunk} />
      <div className="checks"><label><input type="checkbox" name="allowReceive" defaultChecked={trunk?.allowReceive} />允许接收</label>
      <label><input type="checkbox" name="allowSend" defaultChecked={trunk?.allowSend} />允许送话</label></div>
    </>}
    {(mode === "inbound" || mode === "outbound") &&
      <label>{mode === "inbound" ? "来源运营商" : "出口运营商"}
        <select required name={mode === "inbound" ? "sourceTrunkId" : "targetTrunkId"}>
          <option value="">{carriers.length ? "请选择中继" : "请先创建运营商中继"}</option>
          {carriers.map(t => <option key={t.id} value={t.id}>{t.code}</option>)}
        </select>
      </label>}
    {mode === "inbound" && <>
      <label>完整 DID<input name="did" {...digits} /></label>
      <label>目标类型<select onChange={e => setPhone(e.target.value === "phone")}>
        <option value="phone">话机</option><option value="trunk">客户中继</option>
      </select></label>
      <label>呼入目标<select key={account + String(phone)} name={phone ? "extensionId" : "targetTrunkId"} required>
        <option value="">请选择本账户的目标</option>
        {phone ? data.extensions.filter(t => t.accountId === account).map(t =>
          <option key={t.id} value={t.id}>{t.username}@{t.domain}</option>) :
          data.trunks.filter(t => t.accountId === account).map(t => <option key={t.id} value={t.id}>{t.code}</option>)}
      </select></label>
    </>}
    {mode === "outbound" && <>
      <label>号码前缀<input name="prefix" {...digits} /></label>
      <label>优先级<input name="priority" required type="number" min={0} max={4294967295} defaultValue={0} /></label>
      <p>先匹配最长前缀，相同前缀优先选择数值更大的规则。</p>
    </>}
    {mode === "preview" && <label>被叫号码<input name="number" {...digits} /></label>}
    {mode !== "trunks" && mode !== "preview" &&
      <label className="check"><input type="checkbox" name="enabled" defaultChecked={extension?.enabled} />保存后启用</label>}
  </>;
}

type Props = { mode: Mode; data: Access; extension?: Extension; trunk?: Trunk; close: () => void; saved: () => void };
export function Editor({ mode, data, extension, trunk, close, saved }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [match, setMatch] = useState<Match>();
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy) return;
    const body = Object.fromEntries(Array.from(new FormData(e.currentTarget), ([k, v]) =>
      [k, ["sourcePort", "gatewayPort", "priority"].includes(k) ? Number(v) :
        ["enabled", "allowReceive", "allowSend"].includes(k) ? true : v]));
    if (mode === "trunks" && !Object.hasOwn(body, "sourceIp")) {
      body.sourceIp = body.gatewayIp;
      body.sourcePort = body.gatewayPort;
      body.sourceProto = body.gatewayProto;
    }
    setBusy(true);
    setError("");
    try {
      if (mode === "preview") setMatch(await request(mode, "POST", body));
      else {
        if (extension) await request("extensions/" + extension.id, "PUT", { ...body, enabled: body.enabled === true });
        else if (trunk) await request("trunks/" + trunk.id, "PUT", {
          ...body, allowReceive: body.allowReceive === true, allowSend: body.allowSend === true,
        });
        else await request(mode, "POST", body);
        saved();
      }
    } catch (err) { setError((err as Error).message); }
    finally { setBusy(false); }
  }
  return <dialog ref={dialog} aria-labelledby="editor-title" onCancel={e => { e.preventDefault(); if (!busy) close(); }}>
    <form onSubmit={submit} onChange={() => setMatch(undefined)}>
      <header><h2 id="editor-title">{mode === "preview" ? "呼出匹配预览" : (extension || trunk ? "编辑" : "新增") + titles[mode]}</h2>
        <button type="button" aria-label="关闭" onClick={close} disabled={busy}><X size={20} /></button>
      </header>
      <Fields data={data} mode={mode} extension={extension} trunk={trunk} />
      {match && <div role="status" className="result">匹配 {match.prefix} · 优先级 {match.priority} · 出口 {match.code}</div>}
      {error && <div role="alert">{error}</div>}
      <footer><Button type="button" variant="tertiary" isDisabled={busy} onPress={close}>取消</Button>
        <Button type="submit" isDisabled={busy}>{busy ? "处理中…" : mode === "preview" ? "查询匹配" : "保存"}</Button></footer>
    </form>
  </dialog>;
}
