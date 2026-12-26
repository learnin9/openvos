import { useEffect, useRef, useState } from "react";
import type { Access, Mapping, Match } from "../lib/access";
import type { RecordDefaults } from "../lib/record-filters";
import { callerSetup, mappingConflicts } from "../lib/dial";
import { RuleTest } from "./dial-plan";

const digits = { pattern: "[0-9]+", maxLength: 64, inputMode: "numeric" as const };

function conflictText(item: Mapping) {
  return "已被映射 #" + item.id + " 占用（" + (item.needsReview ? "待核对" : item.enabled ? "已启用" : "已停用") + "），请编辑原记录或更换。";
}

export function MappingFields({ data, mapping, defaults }: { data: Access; mapping?: Mapping; defaults?: RecordDefaults }) {
  const [customer, setCustomer] = useState(mapping?.needsReview ? "" : mapping?.customerId ?? defaults?.customerId ?? "");
  const [extension, setExtension] = useState(mapping?.needsReview ? "" : mapping?.extensionId ?? defaults?.extensionId ?? "");
  const [caller, setCaller] = useState(mapping?.caller ?? "");
  const [called, setCalled] = useState(mapping?.called ?? "");
  const trunk = data.trunks.find(t => t.id === customer);
  const phone = data.extensions.find(e => e.id === extension);
  const accounts = new Map(data.accounts.map(a => [a.id, a]));
  const owner = accounts.get(phone?.accountId ?? "");
  const source = accounts.get(trunk?.accountId ?? "");
  const conflicts = mappingConflicts(data.mappings, mapping?.id, customer, caller, phone);
  const missing = trunk && callerSetup(trunk);
  const hasCarrier = data.trunks.some(t => t.kind === "carrier" && t.allowSend && t.plan?.mapCalled);
  return <>
    {mapping?.needsReview && <p role="alert">关联设备已变更。请重新选择中继和话机，并核对计费账户后再启用。</p>}
    <label>平台话机<select required name="extensionId" value={extension} onChange={e => setExtension(e.target.value)}
      aria-invalid={!!conflicts.phone} aria-describedby={conflicts.phone ? "phone-conflict" : undefined}>
      <option value="">{data.extensions.length ? "请选择话机" : "请先在话机管理新增话机"}</option>
      {data.extensions.map(e => <option key={e.id} value={e.id}>
        {e.username}@{e.domain} · {accounts.get(e.accountId)?.code}{!e.enabled && "（已停用）"}</option>)}
    </select></label>
    {conflicts.phone && <p role="alert" id="phone-conflict">此话机或账户下的同号话机{conflictText(conflicts.phone)}</p>}
    {phone && !phone.enabled && <p className="number-warning">话机已停用。启用映射后，主叫或被叫命中时都会拒绝呼叫。</p>}
    <section className="map-section">
      <h3>主叫映射 · 客户中继接入</h3>
      <div className="number-pair">
        <label>客户中继<select required name="customerId" value={customer} onChange={e => setCustomer(e.target.value)}>
          <option value="">{data.trunks.some(t => t.kind === "customer") ? "请选择来源" : "请先新增客户中继"}</option>
          {data.trunks.filter(t => t.kind === "customer").map(t => <option key={t.id} value={t.id}>{t.code}</option>)}
        </select></label>
        <label>接收规则处理后的主叫<input required {...digits} name="caller" placeholder="如 88001" value={caller}
          aria-invalid={!!conflicts.caller} aria-describedby={conflicts.caller ? "caller-conflict" : undefined}
          onChange={e => setCaller(e.target.value)} /></label>
      </div>
      {conflicts.caller && <p role="alert" id="caller-conflict">该中继上的主叫{conflictText(conflicts.caller)}</p>}
      {trunk?.plan?.inCaller?.trim() && <details key={customer}>
        <summary>用原始主叫计算要填的号码</summary>
        <RuleTest rules={trunk.plan.inCaller} label="原始主叫" apply={setCaller} />
      </details>}
      {trunk && phone && source && owner ? <>
        <p>主叫 {caller || "待填写"} → {phone.username}{trunk.plan?.useExtension && "，再应用话机拨号规则和并发上限"}。</p>
        <p>{source.id !== owner.id && "跨账户映射（中继 " + source.code + "，话机 " + owner.code + "）。"}命中后按{trunk.plan?.billExtension ? "话机" : "中继"}账户
          <b> {(trunk.plan?.billExtension ? owner : source).code} </b>选路和计费。
          {trunk.plan?.billExtension && trunk.rateGroupId && "不使用中继专属销售费率。"}</p>
        {(!source.enabled || (trunk.plan?.billExtension && !owner.enabled)) &&
          <p className="number-warning">所需账户已停用，当前无法从该中继呼出。</p>}
      </> : <p>接收规则先处理主叫，匹配后才改为话机号码。</p>}
      {missing && <p className="number-warning">此中继尚未开启「{missing}」。保存映射不会自动开启。</p>}
    </section>
    <section className="map-section">
      <h3>被叫映射 · 运营商送出</h3>
      <label>映射后的被叫<input required {...digits} name="called" placeholder="如 13800000001"
        value={called} onChange={e => setCalled(e.target.value)} /></label>
      <p>所选出口开启被叫号码变换，计费账户为 {owner?.code || "话机账户"} 且路由被叫为 {phone?.username || "话机号码"} 时，
        被叫改为 {called || "上方号码"}，再执行运营商送出规则。两次映射独立匹配。</p>
      {!hasCarrier && <p className="number-warning">还没有同时开启「允许送话」和「被叫号码变换」的运营商中继。</p>}
    </section>
    <label>备注<input name="note" maxLength={255} defaultValue={mapping?.note} /></label>
    <label className="check"><input type="checkbox" name="enabled" defaultChecked={mapping?.enabled ?? true} />启用映射</label>
  </>;
}

export function sourceFields(source: string) {
  if (source?.startsWith("e")) return { extensionId: source.slice(1) };
  if (source?.startsWith("t")) return { customerId: source.slice(1) };
  return {};
}

export function CallSource({ account, data, quote = false, mapping, initial }: {
  account: string; data: Access; quote?: boolean; mapping?: Mapping; initial?: { source: string; caller: string };
}) {
  const [source, setSource] = useState(initial?.source ?? (mapping ? "t" + mapping.customerId : ""));
  const trunk = source.startsWith("t") ? data.trunks.find(t => t.id === source.slice(1)) : undefined;
  const phone = source.startsWith("e") ? data.extensions.find(e => e.id === source.slice(1)) : undefined;
  const preset = mapping && trunk?.id === mapping.customerId ? mapping : undefined;
  return <>
    <label>呼出来源<select name="source" value={source} onChange={e => setSource(e.target.value)}>
      <option value="">仅账户 · 跳过接入侧规则</option>
      {data.extensions.filter(e => e.accountId === account).map(e =>
        <option key={e.id} value={"e" + e.id}>话机 · {e.username}@{e.domain}{!e.enabled && "（已停用）"}</option>)}
      {data.trunks.filter(t => t.kind === "customer" && t.accountId === account).map(t =>
        <option key={t.id} value={"t" + t.id}>客户中继 · {t.code}{(!t.allowReceive || !t.plan?.customerOutbound) && "（未开放呼出）"}</option>)}
    </select></label>
    {trunk && !quote && (!trunk.allowReceive || !trunk.plan?.customerOutbound) &&
      <p className="number-warning">请先在客户中继开启「允许接收」和「允许客户中继发起呼出」。</p>}
    {phone ? <label>原始主叫（话机号码）<input readOnly value={phone.username} /></label> :
      <label>原始主叫<input key={source} {...digits} name="caller"
      defaultValue={initial?.source === source ? initial.caller : trunk?.plan?.inCaller?.trim() ? "" : preset?.caller}
      required={!!trunk && !quote} placeholder={trunk && !quote ? "中继送入的主叫" : "选填"} /></label>}
    {preset && trunk?.plan?.inCaller?.trim() && <p>请输入处理前的主叫，接收规则处理后须为 {preset.caller} 才能命中此映射。</p>}
    {trunk && quote && <p>留空主叫会跳过主叫映射和话机计费，按客户中继选取销售价。</p>}
  </>;
}

export function PreviewFields({ data, mapping }: { data: Access; mapping?: Mapping }) {
  const customer = data.trunks.find(t => t.id === mapping?.customerId);
  const [account, setAccount] = useState(customer?.accountId ?? "");
  const [exit, setExit] = useState(false);
  return <>
    {mapping && <label>验证方式<select value={exit ? "exit" : "entry"} onChange={e => {
      const next = e.target.value === "exit";
      setExit(next);
      setAccount(next ? mapping.accountId : customer?.accountId ?? "");
    }}>
      <option value="entry">从客户中继呼出 · 验证完整路径</option>
      <option value="exit">仅验证出口 · 使用话机账户和路由被叫</option>
    </select></label>}
    {mapping && !mapping.enabled && <p className="number-warning">这条映射已停用，本次按当前生效的配置预览。</p>}
    <div className="number-pair">
      <label>来源账户<select name="accountId" required value={account} onChange={e => setAccount(e.target.value)}>
        <option value="">请选择账户</option>
        {data.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}{!a.enabled && "（已停用）"}</option>)}
      </select></label>
      {!exit && <CallSource key={account} account={account} data={data} mapping={customer?.accountId === account ? mapping : undefined} />}
      <label>{exit ? "路由被叫" : "原始被叫"}<input key={String(exit)} name="number" required {...digits}
        defaultValue={exit ? mapping?.username : ""} placeholder={exit ? "话机号码" : "实际拨出的号码"} /></label>
    </div>
    {exit && <p>跳过接入规则和主叫映射，直接按所选账户和路由被叫选择出口。</p>}
    <p>仅预览已保存的选路和号码变换。不会发起呼叫，也不检查在线状态、并发、费率或余额。</p>
  </>;
}

export function PreviewResult({ match }: { match: Match }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => { ref.current?.scrollIntoView({ block: "nearest" }); }, [match]);
  const d = match.details;
  return <div role="status" ref={ref} className="number-result">
    <strong>计费账户 {match.account} · 出口 {match.code}</strong>
    <p>命中被叫前缀 {match.prefix} · 优先级 {match.priority}</p>
    <div className="number-stages">
      <span>处理阶段</span><span>主叫</span><span>被叫</span>
      <span>原始</span><b>{match.original.caller || "—"}</b><b>{match.original.called}</b>
      {d?.received && <>
        <span>中继接收后</span><b>{d.received.caller}</b><b>{d.received.called}</b>
        {d.mappedCaller && <><span>主叫映射后</span><b>{d.mappedCaller}</b><b>{d.received.called}</b></>}
      </>}
      <span>路由</span><b>{match.route.caller || "—"}</b><b>{match.route.called}</b>
      {d?.mappedCalled && <><span>被叫映射后</span><b>{match.route.caller || "—"}</b><b>{d.mappedCalled}</b></>}
      <span>送出</span><b>{match.sent.caller || "—"}</b><b>{match.sent.called}</b>
    </div>
    {d?.received && <p>主叫映射{d.mappedCaller ? <>命中 #{d.callerMappingId}，按{d.billExtension ? "话机" : "中继"}账户计费
      {d.useExtension && "，已应用话机规则"}</> : d.mapCaller ? "未命中，沿用中继账户" : "未开启"}。</p>}
    {d && <p>被叫映射{d.mappedCalled ? <>命中 #{d.calledMappingId}，随后执行送出规则</> :
      d.mapCalled ? "未命中，请核对计费账户和路由被叫" : "未开启"}。</p>}
    <p>销售按路由号码，成本按{match.costAfter ? "送出" : "路由"}号码匹配。</p>
  </div>;
}
