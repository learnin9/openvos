import { Button } from "@heroui/react";
import { DialFields } from "./dial-plan";
import { MappingFields, PreviewFields, PreviewResult, sourceFields } from "./number-fields";
import { X } from "lucide-react";
import { FormEvent, useEffect, useRef, useState } from "react";
import { useDialog } from "./use-dialog";
import type { QuotePreset } from "./rate-editor";
import type { RecordDefaults } from "../lib/record-filters";
import { money } from "../lib/reports";
import { Access, AccessSection, Account, CarrierAccount, Extension, Inbound, Mapping, Match, MonthlyMinimumSettlement, Outbound, Trunk, groupLabel, request, titles } from "../lib/access";

type Mode = Exclude<AccessSection, "rates"> | "preview" | "carrierBinding";
export type EditItem =
  | { mode: "mappings"; mapping: Mapping }
  | { mode: "preview"; previewMapping: Mapping }
  | { mode: "accounts"; creditAccount: Account }
  | { mode: "carrierAccounts"; creditAccount: CarrierAccount }
  | { mode: "accounts"; accountProfile: Account }
  | { mode: "accounts"; minimumAccount: Account }
  | { mode: "extensions"; extension: Extension; openPlan?: boolean }
  | { mode: "trunks"; trunk: Trunk; openPlan?: boolean }
  | { mode: "inbound"; inbound: Inbound }
  | { mode: "outbound"; outbound: Outbound }
  | { mode: "carrierAccounts"; carrierAccount: CarrierAccount }
  | { mode: "carrierBinding"; trunk: Trunk };
type FieldsProps = {
  mode: Mode; data: Access; defaults?: RecordDefaults;
  extension?: Extension; trunk?: Trunk; inbound?: Inbound; outbound?: Outbound;
  creditAccount?: Account | CarrierAccount; accountProfile?: Account; carrierAccount?: CarrierAccount; minimumAccount?: Account;
  mapping?: Mapping; previewMapping?: Mapping; openPlan?: boolean;
};

function randomSIPPassword() {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
  let password: string;
  do {
    const bytes = crypto.getRandomValues(new Uint8Array(20));
    password = Array.from(bytes, byte => alphabet[byte % alphabet.length]).join("");
  } while (!/[A-Z]/.test(password) || !/[a-z]/.test(password) || !/[0-9]/.test(password) || !/[-_]/.test(password));
  return password;
}

function SIPPassword({ editing }: { editing: boolean }) {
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

function TrunkEndpoints({ trunk, changed }: { trunk?: Trunk; changed: boolean }) {
  const dynamic = trunk?.accessMode === "dynamic";
  const [mode, setMode] = useState(trunk?.accessMode ?? "fixed");
  const fixed = dynamic ? undefined : trunk;
  const [separateSource, setSeparateSource] = useState(Boolean(trunk && !dynamic &&
    (trunk.sourceIp !== trunk.gatewayIp || trunk.sourcePort !== trunk.gatewayPort || trunk.sourceProto !== trunk.gatewayProto)));
  return <>
    <label>接入方式<select name="accessMode" value={mode} onChange={e => setMode(e.target.value as typeof mode)}>
      <option value="fixed">固定 IP</option>
      <option value="dynamic">动态注册</option>
    </select></label>
    {mode === "dynamic" ? <>
      <div className="field-pair">
        <label>注册账号<input name="registerUser" defaultValue={trunk?.registerUser} placeholder="例如 gw10001"
          required autoComplete="off" maxLength={64} pattern="[a-zA-Z0-9][a-zA-Z0-9_.\-]{0,63}"
          title="字母或数字开头，可含点、横线和下划线" /></label>
        <label>SIP 域名<input name="registerDomain" required defaultValue={trunk?.registerDomain}
          placeholder="sip.example.com" autoCapitalize="none" maxLength={64} /></label>
      </div>
      <SIPPassword editing={dynamic && !changed} />
      {dynamic && !changed && <p>保留原密码可留空。修改账号或域名须填写新密码，改密后网关须重新注册。</p>}
      <p>网关向本平台注册，每次发起呼叫都需支持密码鉴权。建议每 120 秒注册一次，至少开启一个方向。</p>
    </> : <>
      {dynamic && <p role="alert">切换至固定 IP 将移除中继注册账号，保存后按固定来源识别。</p>}
      <Endpoint name="gateway" label="对端地址" trunk={fixed} />
      <label className="check"><input type="checkbox" checked={separateSource}
        onChange={e => setSeparateSource(e.target.checked)} />高级设置：单独指定来话来源</label>
      <Endpoint name="source" label="来话来源" trunk={fixed} hidden={!separateSource} />
    </>}
  </>;
}

const callLimitHelp = <p id="max-calls-help">呼入和呼出合计，振铃也占用名额。填 0 表示不限。</p>;

function CallLimit({ value }: { value?: number }) {
  return <label>并发上限（路）<input name="maxCalls" type="number" min={0} max={65535} required
    defaultValue={value ?? 0} aria-describedby="max-calls-help" /></label>;
}

function CreditLimit({ value = "0" }: { value?: string }) {
  return <>
    <label>欠费额度<span className="amount-field"><input name="creditLimit" inputMode="decimal" required
      aria-describedby="credit-help" pattern="[0-9]{1,6}([.][0-9]{1,6})?" defaultValue={value} /><span>元</span></span></label>
    <p id="credit-help">可用金额为余额加额度。填 0 仅使用余额。</p>
  </>;
}

function BillingMode({ value }: { value: Account["billingMode"] }) {
  return <label>付费模式<select name="billingMode" defaultValue={value}>
    <option value="prepaid">预付费</option><option value="postpaid">后付费</option></select></label>;
}

function MonthlyMinimumFields({ account }: { account: Account }) {
  const [entries, setEntries] = useState<MonthlyMinimumSettlement[]>();
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    request(`accounts/${account.id}/monthly-minimum`, "GET", undefined, controller.signal)
      .then(setEntries).catch(err => { if (!controller.signal.aborted) setError(err.message); });
    return () => controller.abort();
  }, [account.id]);

  return <>
    <p>{account.code} · {account.name} · 当前余额 {money(account.balance)} 元</p>
    {account.monthlyMinimumDue && <p>本期最低消费 {money(account.monthlyMinimumActive)} 元，下次月结 {new Date(account.monthlyMinimumDue).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false })}（北京时间）。</p>}
    {!account.closed && <>
      <label>月最低消费<span className="amount-field"><input name="monthlyMinimum" inputMode="decimal" required
        aria-describedby="minimum-help" pattern="[0-9]{1,6}([.][0-9]{1,6})?" defaultValue={account.monthlyMinimum ?? "0"} /><span>元</span></span></label>
      <p id="minimum-help">首次设置当月生效。修改金额或填 0 停止套餐，从下月起生效。本期仅补扣通话消费的差额。</p>
    </>}
    <h3>最近 12 期月结流水</h3>
    {error ? <p role="alert">{error}</p> : !entries ? <p role="status">正在读取流水…</p> : entries.length === 0 ? <p>暂无月结流水</p> :
      <ul>{entries.map(entry => <li key={entry.month}><strong>{entry.month}</strong> · 最低消费 {money(entry.minimum)} 元 · 已消费 {money(entry.consumption)} 元
        <br />补扣 {money(entry.amount)} 元 · 余额 {money(entry.balanceBefore)} → {money(entry.balanceAfter)} 元</li>)}</ul>}
  </>;
}

function Fields({ mode, data, defaults, mapping, extension, trunk, inbound, outbound, creditAccount, accountProfile, carrierAccount, minimumAccount, openPlan, previewMapping }: FieldsProps) {
  const [account, setAccount] = useState(extension?.accountId ?? trunk?.accountId ?? inbound?.accountId ?? outbound?.accountId ?? defaults?.accountId ?? "");
  const [customer, setCustomer] = useState(trunk ? trunk.kind === "customer" : !!defaults?.accountId);
  const trunkChanged = trunk && ((trunk.kind === "customer") !== customer || (customer && trunk.accountId !== account));
  const [phone, setPhone] = useState(!inbound?.targetTrunkId);
  const [target, setTarget] = useState(inbound?.extensionId ?? inbound?.targetTrunkId ?? "");
  const carriers = data.trunks.filter(t => t.kind === "carrier");
  const digits = { pattern: "[0-9]+", maxLength: 64, inputMode: "numeric" as const, required: true };
  if (mode === "mappings") return <MappingFields data={data} mapping={mapping} defaults={defaults} />;
  if (mode === "preview") return <PreviewFields data={data} mapping={previewMapping} />;
  if (minimumAccount) return <MonthlyMinimumFields account={minimumAccount} />;
  if (creditAccount) return <>
    <p>{"number" in creditAccount ? "运营商 " + creditAccount.number : "客户 " + creditAccount.code} · {creditAccount.name} · 当前余额 {money(creditAccount.balance)} 元</p>
    <CreditLimit value={creditAccount.creditLimit} />
    {"checkBalance" in creditAccount && !creditAccount.checkBalance && <p>该运营商已关闭余额校验，额度暂不限制新呼出。</p>}
  </>;
  if (mode === "carrierAccounts") return <>
    <div className="field-pair">
      <label>运营商名称<input name="name" defaultValue={carrierAccount?.name} required maxLength={64} /></label>
      <label>运营商结算账号<input name="number" defaultValue={carrierAccount?.number} required maxLength={64} /></label>
    </div>
    {carrierAccount && <p>当前余额 {money(carrierAccount.balance)} 元 · 欠费额度 {money(carrierAccount.creditLimit)} 元。修改账号不会转移或清空余额。</p>}
    <BillingMode value={carrierAccount?.billingMode ?? "postpaid"} />
    {!carrierAccount && <CreditLimit />}
    <label>默认成本费率组
      <select name="rateGroupId" defaultValue={carrierAccount?.rateGroupId ?? ""}>
        <option value="">未设置</option>
        {data.rateGroups.filter(g => g.kind === "cost").map(g => <option key={g.id} value={g.id}>{groupLabel(g)}</option>)}
      </select>
    </label>
    <p>绑定的落地中继可以单独指定成本费率。未指定时沿用结算账户的默认组。</p>
    <label>余额告警阈值（元）<input name="alertThreshold" inputMode="decimal" placeholder="留空不告警"
      pattern="[0-9]{1,6}([.][0-9]{1,6})?" defaultValue={carrierAccount?.alertThreshold ?? ""} /></label>
    <p>扣费后余额降至阈值以下时通知企业微信。填 0 表示转为欠费时通知。</p>
    <label className="check"><input type="checkbox" name="checkBalance" defaultChecked={carrierAccount?.checkBalance} />新呼出校验运营商余额和欠费额度</label>
    <p>两种付费模式均按成本扣款。关闭校验后，余额不足也可送话。开启后只检查新呼叫，不限制在途通话时长。</p>
    {!carrierAccount && <label className="check"><input type="checkbox" name="enabled" defaultChecked />保存后启用</label>}
  </>;
  if (mode === "carrierBinding") return <>
    <p>运营商中继 {trunk?.code}</p>
    <label>运营商结算账户
      <select name="carrierAccountId" defaultValue={trunk?.carrierAccountId ?? ""}>
        <option value="">未绑定</option>
        {data.carrierAccounts.map(a => <option key={a.id} value={a.id}>{a.name} · {a.number}{a.enabled ? "" : "（已停用）"}</option>)}
      </select>
    </label>
    <p>{data.carrierAccounts.length ? "绑定变更会应用于下一通呼出。" : "可以先在「运营商结算账户」创建上家账单账号。"}</p>
  </>;
  const basics = <>
    {mode === "accounts" && <>
      <label>账户编码<input name="code" placeholder="汉字、字母、数字、点、横线或下划线" required
        pattern="[\p{Script=Han}a-zA-Z0-9_.\-]{1,64}" title="请输入 1 至 64 个汉字、英文字母、数字、点、横线或下划线"
        defaultValue={accountProfile?.code} disabled={!!accountProfile} /></label>
      <label>账户名称<input name="name" required maxLength={128} defaultValue={accountProfile?.name} /></label>
      <BillingMode value={accountProfile?.billingMode ?? "prepaid"} />
      <label>公司名称<input name="company" maxLength={128} defaultValue={accountProfile?.company} /></label>
      <label>电子邮箱<input type="email" name="email" maxLength={254} defaultValue={accountProfile?.email} /></label>
      <label>手机号码<input type="tel" name="mobile" maxLength={21} defaultValue={accountProfile?.mobile} /></label>
      {!accountProfile && <CreditLimit />}
    </>}
    {mode === "trunks" && <>
      <label>中继编码<input name="code" required defaultValue={trunk?.code} placeholder="例如 上海电信-GW1"
        pattern="[\p{Script=Han}a-zA-Z0-9_.\-]{1,32}" title="请输入 1 至 32 个汉字、英文字母、数字、点、横线或下划线" /></label>
      <label>中继角色<select name="kind" value={customer ? "customer" : "carrier"}
        onChange={e => setCustomer(e.target.value === "customer")}>
        <option value="carrier">运营商中继</option><option value="customer">客户中继</option>
      </select></label>
    </>}
    {mode !== "accounts" && (mode !== "trunks" || customer) &&
      <label>所属账户<select name="accountId" required value={account} onChange={e => { setAccount(e.target.value); setTarget(""); }}>
        <option value="">{data.accounts.length ? "请选择账户" : "请先创建账户"}</option>
        {data.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
      </select></label>}
    {mode === "extensions" && <>
      <div className="field-pair">
        <label>话机号码<input name="username" defaultValue={extension?.username} autoComplete="off" {...digits} /></label>
        <CallLimit value={extension?.maxCalls} />
      </div>
      {callLimitHelp}
      <label>SIP 域名<input name="domain" defaultValue={extension?.domain} required placeholder="sip.example.com" maxLength={64} /></label>
      <SIPPassword editing={Boolean(extension)} />
      {extension ? <p>仅修改号码或域名时需要填写注册密码，其他修改可留空。</p> :
        <p>保存后无法查看密码原文，注册需要账户和话机均已启用。</p>}
    </>}
    {mode === "trunks" && <>
      <TrunkEndpoints trunk={trunk} changed={!!trunkChanged} />
      {trunkChanged && <p role="alert">更换角色或所属账户后，请重新配置拨号规则和号码变换。
        {(trunk.rateGroupId || trunk.carrierAccountId) && "原有直接费率和结算账户绑定将解除。"}</p>}
      <div className="checks"><label><input type="checkbox" name="allowReceive" defaultChecked={trunk?.allowReceive} />允许接收</label>
      <label><input type="checkbox" name="allowSend" defaultChecked={trunk?.allowSend} />允许送话</label></div>
      <CallLimit value={trunk?.maxCalls} />
      {callLimitHelp}
    </>}
  </>;
  return <>
    {openPlan ? <details className="device-basics">
      <summary>基本设置 · {trunk?.code ?? extension?.username + "@" + extension?.domain}</summary>
      <div>{basics}</div>
    </details> : basics}
    {mode === "extensions" && <DialFields kind="phone" plan={extension?.plan} expanded={openPlan} />}
    {mode === "trunks" && <DialFields key={customer ? "customer:" + (trunk ? account : "") : "carrier"}
      kind={customer ? "customer" : "carrier"} plan={trunkChanged ? undefined : trunk?.plan} expanded={openPlan} />}
    {(mode === "inbound" || mode === "outbound") &&
      <label>{mode === "inbound" ? "来源运营商" : "出口运营商"}
        <select required name={mode === "inbound" ? "sourceTrunkId" : "targetTrunkId"}
          defaultValue={inbound?.sourceTrunkId ?? outbound?.targetTrunkId ?? ""}>
          <option value="">{carriers.length ? "请选择中继" : "请先创建运营商中继"}</option>
          {carriers.map(t => <option key={t.id} value={t.id}>{t.code}</option>)}
        </select>
      </label>}
    {mode === "inbound" && <>
      <label>完整 DID<input name="did" defaultValue={inbound?.did} {...digits} /></label>
      <p>填写来源运营商接收规则处理后的完整被叫。运营商呼入不查主被叫映射表。</p>
      <label>目标类型<select value={phone ? "phone" : "trunk"} onChange={e => { setPhone(e.target.value === "phone"); setTarget(""); }}>
        <option value="phone">话机</option><option value="trunk">客户中继</option>
      </select></label>
      <label>呼入目标<select value={target} onChange={e => setTarget(e.target.value)} name={phone ? "extensionId" : "targetTrunkId"} required>
        <option value="">请选择本账户的目标</option>
        {phone ? data.extensions.filter(t => t.accountId === account).map(t =>
          <option key={t.id} value={t.id}>{t.username}@{t.domain}</option>) :
          data.trunks.filter(t => t.kind === "customer" && t.accountId === account).map(t => <option key={t.id} value={t.id}>{t.code}</option>)}
      </select></label>
    </>}
    {mode === "outbound" && <>
      <label>号码前缀<input name="prefix" defaultValue={outbound?.prefix} {...digits} /></label>
      <label>优先级<input name="priority" required type="number" min={0} max={4294967295} defaultValue={outbound?.priority ?? 0} /></label>
      <p>按接入规则处理后的路由被叫匹配最长前缀。相同前缀优先选择数值更大的规则。</p>
    </>}
    {!accountProfile && mode !== "trunks" &&
      <label className="check"><input type="checkbox" name="enabled" defaultChecked={extension?.enabled ?? inbound?.enabled ?? outbound?.enabled} />保存后启用</label>}
  </>;
}

type Props = FieldsProps & { close: () => void; saved: (button: HTMLElement | null) => void; quote: (preset: QuotePreset) => void };

function revealDetails(field: Element) {
  for (let panel = field.closest("details"); panel; panel = panel.parentElement?.closest("details") ?? null) {
    panel.open = true;
  }
}

export function Editor({ close: onClose, saved, quote, ...fields }: Props) {
  const { mode, extension, trunk, inbound, outbound, creditAccount, accountProfile, carrierAccount, minimumAccount } = fields;
  const editing = fields.mapping ?? extension ?? inbound ?? outbound;
  const { dialog, close, finish } = useDialog(onClose);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<{ match: Match; preset?: QuotePreset }>();
  const preset = preview?.preset;
  const numbers = ["trunks", "extensions", "mappings", "preview"].includes(mode);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || dialog.current?.inert || minimumAccount?.closed) return;
    if (mode === "mappings") {
      const conflict = e.currentTarget.querySelector<HTMLElement>('[aria-invalid="true"]');
      if (conflict) { conflict.focus(); return; }
    }
    const body: Record<string, unknown> = Object.fromEntries(Array.from(new FormData(e.currentTarget), ([k, v]) =>
      [k, ["sourcePort", "gatewayPort", "priority", "maxCalls"].includes(k) ? Number(v) :
        ["enabled", "allowReceive", "allowSend"].includes(k) ? true : v]));
    if (mode === "extensions" || mode === "trunks") {
      const plan: Record<string, unknown> = {};
      for (const [key, value] of Object.entries(body)) {
        if (!key.startsWith("plan.")) continue;
        plan[key.slice(5)] = (e.currentTarget.elements.namedItem(key) instanceof HTMLInputElement) ? true : value;
        delete body[key];
      }
      body.plan = plan;
    }
    if (mode === "trunks" && body.accessMode === "fixed" && !Object.hasOwn(body, "sourceIp")) {
      body.sourceIp = body.gatewayIp;
      body.sourcePort = body.gatewayPort;
      body.sourceProto = body.gatewayProto;
    }
    setBusy(true);
    setError("");
    try {
      if (mode === "preview") {
        setPreview(undefined);
        const { source = "", ...values } = body;
        const match = await request("preview?numbers=1", "POST", { ...values, ...sourceFields(String(source)) });
        const carrier = fields.data.trunks.find(t => t.kind === "carrier" && t.code === match.code);
        // 试算重新执行接入和映射，必须带原始账户、来源和号码，避免二次改写或跳过跨账户计费。
        setPreview({ match, preset: carrier && {
          accountId: String(values.accountId), source: String(source), carrierId: carrier.id,
          caller: match.original.caller, called: match.original.called,
        } });
      } else {
        if (mode === "carrierBinding" && trunk) {
          const carrierAccountId = body.carrierAccountId;
          await request("trunks/" + trunk.id + "/carrier-account", "PUT", carrierAccountId ? { carrierAccountId } : { clear: true });
        } else if (creditAccount) {
          await request(mode + "/" + creditAccount.id + "/credit-limit", "PUT", { creditLimit: body.creditLimit });
        } else if (minimumAccount) {
          await request("accounts/" + minimumAccount.id + "/monthly-minimum", "PUT", { monthlyMinimum: body.monthlyMinimum });
        } else if (mode === "carrierAccounts") {
          if (!carrierAccount) body.enabled = body.enabled === true;
          await request(carrierAccount ? mode + "/" + carrierAccount.id : mode, carrierAccount ? "PUT" : "POST",
            { ...body, rateGroupId: body.rateGroupId || null, checkBalance: !!body.checkBalance, alertThreshold: body.alertThreshold || null });
        } else if (accountProfile) await request("accounts/" + accountProfile.id, "PUT", body);
        else if (editing) await request(mode + "/" + editing.id, "PUT", { ...body, enabled: body.enabled === true });
        else if (trunk) await request("trunks/" + trunk.id, "PUT", {
          ...body, allowReceive: body.allowReceive === true, allowSend: body.allowSend === true,
        });
        else await request(mode, "POST", body);
        finish(saved);
      }
    } catch (err) {
      const message = (err as Error).message;
      setError(message);
      const groups = dialog.current?.querySelectorAll<HTMLDetailsElement>(".rule-group") ?? [];
      const group = Array.from(groups).find(item => item.dataset.group === message.split(" · ")[0]);
      if (group) {
        revealDetails(group);
        requestAnimationFrame(() => group.querySelector("summary")?.focus());
      }
    }
    finally { setBusy(false); }
  }
  return <dialog ref={dialog} className={creditAccount || mode === "carrierBinding" ? "compact-dialog" : numbers ? "number-dialog" : undefined}
    aria-labelledby="editor-title" onCancel={e => { e.preventDefault(); if (!busy) close(); }}>
    <form onSubmit={submit} onChange={() => { setPreview(undefined); setError(""); }}
      onInvalidCapture={e => revealDetails(e.target as Element)}>
      <header><h2 id="editor-title">{minimumAccount ? "月最低消费" : mode === "carrierBinding" ? "绑定运营商结算账户" : creditAccount ? "调整欠费额度" :
        mode === "preview" ? "呼出匹配预览" : (editing || trunk || carrierAccount || accountProfile ? "编辑" : "新增") +
        (mode === "mappings" ? "号码映射" : titles[mode])}</h2>
        <button type="button" aria-label="关闭" onClick={close} disabled={busy}><X size={20} /></button>
      </header>
      <div className="dialog-body" inert={busy}>
        <Fields {...fields} />
        {preview && <PreviewResult match={preview.match} />}
      </div>
      {error && <div role="alert">{error}</div>}
      <footer><Button type="button" variant="tertiary" isDisabled={busy} onPress={close}>{minimumAccount?.closed ? "关闭" : "取消"}</Button>
        {preset && <Button type="button" variant="tertiary" isDisabled={busy} onPress={() => quote(preset)}>试算费用</Button>}
        {!minimumAccount?.closed && <Button type="submit" isDisabled={busy}>{busy ? "处理中…" : mode === "preview" ? "查询匹配" : "保存"}</Button>}</footer>
    </form>
  </dialog>;
}
