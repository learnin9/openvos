import { useState } from "react";
import type { Access, DialPlan, Mapping, Match } from "../lib/access";

const digits = { pattern: "[0-9]+", maxLength: 64, inputMode: "numeric" as const };

export function MappingFields({ data, mapping }: { data: Access; mapping?: Mapping }) {
  const [customer, setCustomer] = useState(mapping?.needsReview ? "" : mapping?.customerId ?? "");
  const [extension, setExtension] = useState(mapping?.needsReview ? "" : mapping?.extensionId ?? "");
  const trunk = data.trunks.find(t => t.id === customer);
  const phone = data.extensions.find(e => e.id === extension);
  const owner = data.accounts.find(a => a.id === phone?.accountId);
  return <>
    {mapping?.needsReview && <p role="alert">关联设备已变更。请重新选择中继和话机，并核对计费账户后再启用。</p>}
    <label>客户中继<select required name="customerId" value={customer} onChange={e => setCustomer(e.target.value)}>
      <option value="">请选择来话来源</option>
      {data.trunks.filter(t => t.kind === "customer").map(t => <option key={t.id} value={t.id}>{t.code}</option>)}
    </select></label>
    <label>呼入主叫<input required {...digits} name="caller" defaultValue={mapping?.caller} /></label>
    <label>平台话机<select required name="extensionId" value={extension} onChange={e => setExtension(e.target.value)}>
      <option value="">请选择话机</option>
      {data.extensions.map(e => <option key={e.id} value={e.id}>{e.username}@{e.domain}</option>)}
    </select></label>
    {owner && <p>话机账户为 {owner.code} · {owner.name}。{trunk && owner.id !== trunk.accountId &&
      "与中继账户不同，开启话机计费后将使用此账户的路由和余额。"}</p>}
    <label>呼出被叫<input required {...digits} name="called" defaultValue={mapping?.called} /></label>
    <p>按计费账户和平台话机号码匹配，再执行出口拨号规则。</p>
    <label>备注<input name="note" maxLength={255} defaultValue={mapping?.note} /></label>
    <label className="check"><input type="checkbox" name="enabled" defaultChecked={mapping?.enabled ?? true} />启用映射</label>
  </>;
}

export function DialFields({ kind, plan }: { kind: "phone" | "carrier" | "customer"; plan?: DialPlan }) {
  const [map, setMap] = useState(Boolean(plan?.mapCaller));
  const rules = (name: "inCaller" | "inCalled" | "outCaller" | "outCalled", label: string) =>
    <label>{label}<textarea rows={2} name={"plan." + name} spellCheck={false} maxLength={1536}
      placeholder="留空保持原号" defaultValue={plan?.[name]} /></label>;
  const check = (key: keyof DialPlan, label: string) =>
    <label className="check"><input type="checkbox" name={"plan." + key} defaultChecked={!!plan?.[key]} />{label}</label>;
  return <details className="dial-plan">
    <summary>拨号规则{kind !== "phone" && "与号码变换"}{plan && Object.values(plan).some(Boolean) && " · 已配置"}</summary>
    <p>每行一条，最长前缀优先，同长度按行序。用 <code>9:</code> 删首位 9，<code>*:0086*</code> 加前缀，<code>010:025</code> 替换区号。</p>
    <p>原号中 ? 匹配一位，目标中 $ 保留对应位。L、E、G 限制剩余位数小于、等于、大于指定值，如 13E9。</p>
    {rules("inCaller", "收到的主叫")}
    {rules("inCalled", "收到的被叫")}
    {kind !== "phone" && <>{rules("outCaller", "送出的主叫")}{rules("outCalled", "送出的被叫")}</>}
    {kind === "customer" && <>
      {check("customerOutbound", "允许客户中继发起呼出")}
      <p>同时需开启接收。呼出会产生话费，固定 IP 须核对来源，动态注册须通过逐通鉴权。</p>
      <label className="check"><input type="checkbox" name="plan.mapCaller" checked={map}
        onChange={e => setMap(e.target.checked)} />主叫号码变换</label>
      {map && <>{check("billExtension", "按映射话机所属账户选路和计费")}
        {check("useExtension", "应用映射话机的拨号规则和并发上限")}</>}
    </>}
    {kind === "carrier" && <>
      {check("mapCalled", "被叫号码变换")}
      {check("costAfter", "按送出号码匹配运营商成本费率")}
      <p>默认按路由号码匹配。客户销售费率始终使用路由号码。</p>
    </>}
  </details>;
}

export function sourceFields(source: string) {
  if (source?.startsWith("e")) return { extensionId: source.slice(1) };
  if (source?.startsWith("t")) return { customerId: source.slice(1) };
  return {};
}

export function CallSource({ account, data, quote = false }: { account: string; data: Access; quote?: boolean }) {
  const [source, setSource] = useState("");
  return <>
    <label>呼出来源<select name="source" value={source} onChange={e => setSource(e.target.value)}>
      <option value="">仅账户 · 跳过接入侧规则</option>
      {data.extensions.filter(e => e.accountId === account).map(e =>
        <option key={e.id} value={"e" + e.id}>话机 · {e.username}@{e.domain}</option>)}
      {data.trunks.filter(t => t.kind === "customer" && t.accountId === account).map(t =>
        <option key={t.id} value={"t" + t.id}>客户中继 · {t.code}</option>)}
    </select></label>
    {!source.startsWith("e") && <label>主叫号码<input {...digits} name="caller"
      required={source.startsWith("t") && !quote} placeholder={source && !quote ? "请输入中继送入的主叫" : "选填"} /></label>}
  </>;
}

export function PreviewResult({ match }: { match: Match }) {
  return <div role="status" className="result">
    <strong>{match.account} · 匹配 {match.prefix} · 优先级 {match.priority} · 出口 {match.code}</strong>
    {([["原始", match.original], ["路由", match.route], ["送出", match.sent]] as const).map(([label, n]) =>
      <p key={label}>{label}主叫 {n.caller || "—"}　被叫 {n.called}</p>)}
    <p>销售按路由号码，成本按{match.costAfter ? "送出" : "路由"}号码匹配</p>
  </div>;
}
