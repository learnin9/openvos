import { Plus, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { DialPlan, DialResult, request } from "../lib/access";
import { actions, completeRow, dialRow, DialRow, ruleText } from "../lib/dial";

const names = { inCaller: "接收主叫", inCalled: "接收被叫", outCaller: "送出主叫", outCalled: "送出被叫" };
const digits = { required: true, maxLength: 64, pattern: "[0-9]+", inputMode: "numeric" as const };
const emptyRow: DialRow = { action: "strip", from: "", to: "" };

function RuleInputs({ row, line, change, remove }: {
  row: DialRow; line: number; change: (row: DialRow) => void; remove: () => void;
}) {
  const { action, from, to } = row;
  const whole = action === "whole";
  return <div className="rule-inputs" role="group" aria-label={"第 " + line + " 行"}>
    <label>第 {line} 行<select value={action} onChange={e => {
      const next = e.target.value as DialRow["action"];
      if (next === "text") change({ action: next, from: ruleText(row), to: "" });
      else change({ action: next, from: action === "text" || next === "add" ? "" : from, to: next === "strip" ? "" : to });
    }}>
      {Object.entries(actions).map(([key, label]) => <option value={key} key={key}>{label}</option>)}
    </select></label>
    {action === "text" ? <label>规则<input value={from} spellCheck={false} placeholder="如 13E9:8613"
      onChange={e => change({ ...row, from: e.target.value })} /></label> : <>
      {action !== "add" && <label>{whole ? "匹配前缀（选填）" : "原前缀"}
        <input {...digits} required={!whole} placeholder={whole ? "留空匹配全部" : "如 9"} value={from}
          onChange={e => change({ ...row, from: e.target.value })} /></label>}
      {action !== "strip" && <label>{whole ? "固定号码" : "新前缀"}
        <input {...digits} value={to} placeholder={whole ? "如 1001" : "如 0086"}
          onChange={e => change({ ...row, to: e.target.value })} /></label>}
    </>}
    <button type="button" className="row-edit row-delete" aria-label={"移除第 " + line + " 行"} onClick={remove}><Trash2 size={16} /></button>
  </div>;
}

export function RuleTest({ rules, label, incomplete, apply }: {
  rules: string; label: string; incomplete?: boolean; apply?: (number: string) => void;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const [number, setNumber] = useState("");
  const [feedback, setFeedback] = useState<{ rules: string; number: string; result?: DialResult; error?: string }>();
  useEffect(() => {
    if (incomplete || (!rules && !number)) return;
    const controller = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        const result = await request("preview/dial", "POST", { rules, number }, controller.signal);
        if (!controller.signal.aborted) setFeedback({ rules, number, result });
      } catch (err) {
        if (!controller.signal.aborted) setFeedback({ rules, number, error: (err as Error).message });
      }
    }, 350);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [rules, number, incomplete]);
  const current = feedback?.rules === rules && feedback.number === number ? feedback : undefined;
  const result = current?.result;
  useEffect(() => {
    if (current && panel.current?.matches(":focus-within")) panel.current.scrollIntoView({ block: "nearest" });
  }, [current]);
  return <div ref={panel} className="rule-test">
    <label>{apply ? "原始主叫" : "测试号码"}<input inputMode="numeric" aria-label={label + "测试号码"} value={number}
      onKeyDown={e => { if (e.key === "Enter") e.preventDefault(); }}
      autoComplete="off" onChange={e => setNumber(e.target.value)} placeholder="输入号码自动试验" /></label>
    <div role="status" aria-atomic="true">
      {incomplete ? "请先填完整每行数字，再试验或切换文本。" :
        current?.error ? <span className="rule-error">{current.error}</span> :
        !rules && !number ? "仅试验这组规则，不保存配置。" :
        !result ? "校验中…" : !number ? (apply ? "使用该中继已保存的接收主叫规则。" : "格式正确，输入号码查看结果。") :
        <><strong>{result.number}</strong>
          {result.line ? "命中第 " + result.line + " 行 · " + result.rule : "未命中，保留原号"}</>}
    </div>
    {apply && <button type="button" className="row-edit" disabled={!result?.number}
      onClick={() => result && apply(result.number)}>填入主叫</button>}
  </div>;
}

function RuleGroup({ name, value = "" }: { name: keyof typeof names; value?: string }) {
  const [open, setOpen] = useState(false);
  const [textMode, setTextMode] = useState(false);
  const [rows, setRows] = useState(() => value ? value.split("\n").map(dialRow) : []);
  const label = names[name];
  const rules = rows.map(ruleText).join("\n");
  const count = rows.filter(r => ruleText(r).trim()).length;
  const incomplete = !textMode && !rows.every(completeRow);
  return <details className="rule-group" data-group={label} onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>{label}<span>{incomplete ? "待填写" : count ? count + " 条" : "保留原号"}</span></summary>
    <div className="rule-content" onKeyDown={e => {
      if (e.key === "Enter" && e.target instanceof HTMLInputElement) e.preventDefault();
    }}>
      <textarea hidden={!textMode} aria-label={label + "规则文本"} name={"plan." + name} rows={4}
        spellCheck={false} placeholder="每行一条，如 9:" value={rules}
        onChange={e => setRows(e.target.value ? e.target.value.split("\n").map(dialRow) : [])} />
      {textMode ? <p>用英文冒号分隔原前缀和目标。<code>?</code> 匹配一位，<code>$</code> 保留对应位。
        <code>13E9</code> 表示 13 后恰好 9 位，L 表示少于，G 表示多于。每组最多 1536 字节。</p> :
        rows.map((row, i) => <RuleInputs key={i} line={i + 1} row={row}
          change={next => setRows(rows.map((r, j) => j === i ? next : r))}
          remove={() => setRows(rows.filter((_, j) => j !== i))} />)}
      {rows.some(r => /^\*:[0-9]+$/.test(ruleText(r).trim())) &&
        <p className="number-warning">整号替换未指定前缀，所有未匹配更长前缀的号码都会变成固定号码。要保留原号，请选「添加前缀」。</p>}
      {count > 1 && rows.some(r => r.action === "add") && <p>添加前缀只作用于没有匹配更长前缀的号码。</p>}
      <div className="rule-actions">
        {!textMode && <button type="button" className="row-edit" onClick={() => setRows([...rows, emptyRow])}>
          <Plus size={16} />添加规则</button>}
        <button type="button" className="row-edit" disabled={incomplete} onClick={() => setTextMode(!textMode)}>
          {textMode ? "按行编辑" : "编辑文本"}</button>
      </div>
      {open && <RuleTest rules={rules} label={label} incomplete={incomplete} />}
    </div>
  </details>;
}

export function DialFields({ kind, plan, expanded }: {
  kind: "phone" | "carrier" | "customer"; plan?: DialPlan; expanded?: boolean;
}) {
  const [map, setMap] = useState(Boolean(plan?.mapCaller));
  const check = (key: keyof DialPlan, label: string) =>
    <label className="check"><input type="checkbox" name={"plan." + key} defaultChecked={!!plan?.[key]} />{label}</label>;
  return <details className="dial-plan" open={expanded}>
    <summary>拨号规则{kind !== "phone" && "与号码变换"}{plan && Object.values(plan).some(Boolean) && " · 已配置"}</summary>
    <p>每组只执行一条规则。最长前缀优先，等长时选靠前的一条。</p>
    <h3>{kind === "carrier" ? "运营商呼入 · 匹配 DID 前" : "客户呼出 · 选路前"}</h3>
    <RuleGroup name="inCaller" value={plan?.inCaller} />
    <RuleGroup name="inCalled" value={plan?.inCalled} />
    {kind === "customer" && <>
      {check("customerOutbound", "允许客户中继发起呼出")}
      <p>需同时允许接收。呼出会产生话费，固定 IP 须核对来源，动态注册须通过逐通鉴权。</p>
      <label className="check"><input type="checkbox" name="plan.mapCaller" checked={map}
        onChange={e => setMap(e.target.checked)} />主叫号码变换</label>
      <fieldset hidden={!map} disabled={!map} className="mapping-options">
        <p>用接收规则处理后的主叫查找平台话机。未命中时仍按中继账户选路和计费。</p>
        {check("billExtension", "按映射话机所属账户选路和计费")}
        {check("useExtension", "应用映射话机的拨号规则和并发上限")}
      </fieldset>
    </>}
    {kind !== "phone" && <>
      <h3>{kind === "carrier" ? "客户呼出 · 送往运营商" : "运营商呼入 · 送往客户"}</h3>
      {kind === "carrier" && <>
        {check("mapCalled", "被叫号码变换")}
        <p>开启后先按计费账户和路由被叫查找话机映射，再执行以下送出规则。</p>
      </>}
      <RuleGroup name="outCaller" value={plan?.outCaller} />
      <RuleGroup name="outCalled" value={plan?.outCalled} />
    </>}
    {kind === "carrier" && <>
      {check("costAfter", "按送出号码匹配运营商成本费率")}
      <p>默认按路由号码匹配。客户销售费率始终使用路由号码。</p>
    </>}
  </details>;
}
