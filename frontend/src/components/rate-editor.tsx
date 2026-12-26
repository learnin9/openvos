import { CallSource, sourceFields } from "./number-fields";
import { Button } from "@heroui/react";
import { X } from "lucide-react";
import { FormEvent, useEffect, useState } from "react";
import { useDialog } from "./use-dialog";
import { Access, Binding, Quote, Rate, RateGroup, groupLabel, request } from "../lib/access";
import { money } from "../lib/reports";

export type QuotePreset = { accountId: string; carrierId: string; source: string; caller: string; called: string };
export type RateMode =
  | { mode: "group"; group?: RateGroup }
  | { mode: "rate"; rate?: Rate }
  | { mode: "binding"; target?: Binding }
  | { mode: "quote"; preset?: QuotePreset };

type Props = {
  editor: RateMode; data: Access; active?: RateGroup;
  close: () => void; saved: (button: HTMLElement | null) => void;
};

const digits = { inputMode: "numeric" as const, pattern: "[0-9]*", maxLength: 64 };
const price = { inputMode: "decimal" as const, pattern: "[0-9]{1,6}([.][0-9]{1,6})?", required: true, placeholder: "0.000000" };
const seconds = { type: "number", min: 1, max: 4294967295, required: true };

function RateFields({ rate, group }: { rate?: Rate; group: RateGroup }) {
  return <>
    <p>{group.kind === "sale" ? "客户销售" : "运营商成本"} · {groupLabel(group)}</p>
    <div className="rate-pair">
      <label>被叫前缀<input name="calledPrefix" {...digits} defaultValue={rate?.calledPrefix} placeholder="不限" /></label>
      <label>主叫前缀<input name="callerPrefix" {...digits} defaultValue={rate?.callerPrefix} placeholder="不限" /></label>
      <label>首段秒数<input name="firstSeconds" {...seconds} defaultValue={rate?.firstSeconds ?? 60} /></label>
      <label>首段费用（元）<input name="firstPrice" {...price} defaultValue={rate?.firstPrice} /></label>
      <label>续段秒数<input name="nextSeconds" {...seconds} defaultValue={rate?.nextSeconds ?? 60} /></label>
      <label>每续段费用（元）<input name="nextPrice" {...price} defaultValue={rate?.nextPrice} /></label>
    </div>
    <p>按整段向上取整。金额最多 6 位整数、6 位小数，免费请填 0。</p>
    <label className="check"><input name="enabled" type="checkbox" defaultChecked={rate?.enabled ?? true} />启用费率</label>
  </>;
}

const targetLabel = { account: "客户账户", customer: "客户中继", carrier: "运营商中继" };

function BindingFields({ data, target, active }: { data: Access; target?: Binding; active?: RateGroup }) {
  const [kind, setKind] = useState<Binding["kind"]>(target?.kind ?? (active?.kind === "cost" ? "carrier" : "account"));
  const [id, setId] = useState(target?.id ?? "");
  const options = kind === "account" ? data.accounts : data.trunks.filter(t => t.kind === kind);
  const current = options.find(t => t.id === id);
  const cost = kind === "carrier";
  const groups = data.rateGroups.filter(g => g.kind === (cost ? "cost" : "sale"));
  const suggested = !target && groups.find(g => g.id === active?.id && g.enabled);
  return <>
    <label>绑定类型<select name="target" value={kind} onChange={e => { setKind(e.target.value as Binding["kind"]); setId(""); }}>
      {Object.entries(targetLabel).map(([key, title]) => <option key={key} value={key}>{title}</option>)}
    </select></label>
    <label>{targetLabel[kind]}<select name="id" required value={id} onChange={e => setId(e.target.value)}>
      <option value="">{options.length ? "请选择" : "请先创建" + targetLabel[kind]}</option>
      {options.map(t => <option key={t.id} value={t.id}>{t.code}{"name" in t && " · " + t.name}</option>)}
    </select></label>
    <label>{cost ? "运营商成本费率组" : "客户销售费率组"}
      <select key={kind + id} name="groupId" required defaultValue={current?.rateGroupId ?? (suggested ? suggested.id : target ? "clear" : "")}>
        <option value="">请选择费率组</option>
        {groups.map(g => <option key={g.id} value={g.id}>{groupLabel(g)}</option>)}
        <option value="clear">{kind === "customer" ? "继承账户销售价" : "不绑定"}</option>
      </select>
    </label>
    <p>{!groups.length ? "请先在费率设置中新增对应类型的费率组。" : cost ? "按选定落地中继的费率计算呼出成本。" : "话机和客户中继默认继承账户销售价。为客户中继单独绑定后，优先使用该组。"}呼入免费。</p>
  </>;
}

function QuoteFields({ data, preset }: { data: Access; preset?: QuotePreset }) {
  const [account, setAccount] = useState(preset?.accountId ?? "");
  const [carrierId, setCarrierId] = useState(preset?.carrierId ?? "");
  const carriers = data.trunks.filter(t => t.kind === "carrier");
  const carrier = carriers.find(t => t.id === carrierId);
  return <>
    <label>来源账户<select required name="accountId" value={account} onChange={e => setAccount(e.target.value)}>
      <option value="">请选择账户</option>
      {data.accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
    </select></label>
    <CallSource key={account} data={data} account={account} quote initial={preset?.accountId === account ? preset : undefined} />
    <label>落地中继<select required name="carrierId" value={carrierId} onChange={e => setCarrierId(e.target.value)}
      aria-describedby="quote-carrier-help">
      <option value="">请选择运营商中继</option>
      {carriers.map(t => <option key={t.id} value={t.id}>{t.code}</option>)}
    </select></label>
    <p id="quote-carrier-help" aria-live="polite">按所选中继试算，不检查路由和在线状态。
      {carrier && <>该中继已{carrier.plan?.mapCalled ? "开启" : "关闭"}被叫映射。销售费率按路由号码，成本费率按{carrier.plan?.costAfter ? "送出" : "路由"}号码匹配。</>}
    </p>
    <label>原始被叫<input {...digits} name="called" required defaultValue={preset?.called} /></label>
    <label>接通时长（秒）<input name="duration" required type="number" min="0" max="4294967.295" step="0.001" defaultValue="61" /></label>
    <p>未接通填 0。</p>
  </>;
}

function Result({ quote }: { quote: Quote }) {
  return <div role="status" className="result">
    {([["应收", quote.sale], ["成本", quote.cost]] as const).map(([label, item]) =>
      <div key={label}>{label} {money(item.amount)} 元 · {item.seconds} 秒 · {item.group}
        <p>被叫前缀 {item.calledPrefix || "不限"} · 主叫前缀 {item.callerPrefix || "不限"}</p>
      </div>)}
    <strong className={quote.profit.startsWith("-") ? "loss" : ""}>毛利 {money(quote.profit)} 元</strong>
  </div>;
}

export function RateEditor({ editor, data, active, close: onClose, saved }: Props) {
  const { dialog, close, finish } = useDialog(onClose);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [quote, setQuote] = useState<Quote>();
  const title = editor.mode === "group" ? (editor.group ? "编辑" : "新增") + "费率组" :
    editor.mode === "rate" ? (editor.rate ? "编辑" : "新增") + "费率" : editor.mode === "quote" ? "呼出试算" : "绑定费率";
  useEffect(() => {
    if (quote) dialog.current?.querySelector(".result")?.scrollIntoView({ block: "nearest" });
  }, [quote, dialog]);

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || dialog.current?.inert) return;
    const fields = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>;
    const enabled = fields.enabled === "on";
    setBusy(true);
    setError("");
    setQuote(undefined);
    try {
      if (editor.mode === "quote") {
        const { duration, source, ...body } = fields;
        setQuote(await request("quote", "POST", { ...body, ...sourceFields(source), durationMs: Math.round(Number(duration) * 1000) }));
        return;
      }
      if (editor.mode === "binding") {
        const { target, id, groupId } = fields;
        await request("rate-bindings/" + id, "PUT", groupId === "clear" ? { target, clear: true } : { target, groupId });
      } else if (editor.mode === "group") {
        const group = editor.group;
        await request(group ? "rateGroups/" + group.id : "rateGroups", group ? "PUT" : "POST",
          { name: fields.name, kind: group?.kind ?? fields.kind, enabled });
      } else {
        const rate = editor.rate;
        await request(rate ? "rates/" + rate.id : "rates", rate ? "PUT" : "POST",
          { ...fields, groupId: rate?.groupId ?? active!.id, firstSeconds: Number(fields.firstSeconds), nextSeconds: Number(fields.nextSeconds), enabled });
      }
      finish(saved);
    } catch (err) { setError((err as Error).message); }
    finally { setBusy(false); }
  }
  return <dialog ref={dialog} aria-labelledby="rate-title" onCancel={e => { e.preventDefault(); if (!busy) close(); }}>
    <form onSubmit={submit} onChange={() => { setQuote(undefined); setError(""); }}>
      <header><h2 id="rate-title">{title}</h2>
        <button type="button" aria-label="关闭" onClick={close} disabled={busy}><X size={20} /></button>
      </header>
      <div className="dialog-body">
        <fieldset className="rate-fields" disabled={busy}>
          {editor.mode === "group" && <>
            <label>费率组名称<input name="name" required maxLength={64} defaultValue={editor.group?.name} /></label>
            <label>费率类型<select name="kind" disabled={!!editor.group} defaultValue={editor.group?.kind}>
              <option value="sale">客户销售 · 应收</option><option value="cost">运营商落地 · 成本</option>
            </select></label>
            <label className="check"><input name="enabled" type="checkbox" defaultChecked={editor.group?.enabled ?? true} />启用费率组</label>
          </>}
          {editor.mode === "rate" && <RateFields rate={editor.rate} group={active!} />}
          {editor.mode === "binding" && <BindingFields data={data} target={editor.target} active={active} />}
          {editor.mode === "quote" && <QuoteFields data={data} preset={editor.preset} />}
        </fieldset>
        {quote && <Result quote={quote} />}
      </div>
      {error && <div role="alert">{error}</div>}
      <footer><Button type="button" variant="tertiary" isDisabled={busy} onPress={close}>取消</Button>
        <Button type="submit" isDisabled={busy}>{busy ? "处理中…" : editor.mode === "quote" ? "试算" : "保存"}</Button></footer>
    </form>
  </dialog>;
}
