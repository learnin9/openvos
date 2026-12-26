import type { Extension, Mapping, Trunk } from "./access";

export const actions = { strip: "删除前缀", add: "添加前缀", replace: "替换前缀", whole: "替换整号", text: "自定义" };
export type DialRow = { action: keyof typeof actions; from: string; to: string };

// 只识别可以无损回写的常用格式，其余逐行保留。匹配、校验和实际改写都由 Go 处理。
export function dialRow(line: string): DialRow {
  const prefix = /^([0-9]+):([0-9]*)$/.exec(line);
  if (prefix) return { action: prefix[2] ? "replace" : "strip", from: prefix[1], to: prefix[2] };
  const add = /^\*:([0-9]+)\*$/.exec(line);
  if (add) return { action: "add", from: "", to: add[1] };
  const whole = /^([0-9]*)\*:([0-9]+)$/.exec(line);
  if (whole) return { action: "whole", from: whole[1], to: whole[2] };
  return { action: "text", from: line, to: "" };
}

export function ruleText({ action, from, to }: DialRow) {
  switch (action) {
    case "strip": return from + ":";
    case "add": return "*:" + to + "*";
    case "replace": return from + ":" + to;
    case "whole": return from + "*:" + to;
    case "text": return from;
  }
}

// 未填完的替换行不能序列化为有效的删除规则，也不能通过切换编辑模式绕开必填项。
export function completeRow({ action, from, to }: DialRow) {
  if (action === "text") return true;
  const valid = (s: string) => /^[0-9]{1,64}$/.test(s);
  return (action === "add" || (action === "whole" && !from) || valid(from)) &&
    (action === "strip" || valid(to));
}

export function mappingConflicts(items: Mapping[], id: string | undefined, customer: string, caller: string, phone?: Extension) {
  const other = items.filter(m => m.id !== id);
  return {
    caller: other.find(m => m.customerId === customer && m.caller === caller),
    phone: phone && other.find(m => m.extensionId === phone.id ||
      (m.accountId === phone.accountId && m.username === phone.username)),
  };
}

export function callerSetup(trunk: Trunk) {
  return [
    !trunk.allowReceive && "允许接收",
    !trunk.plan?.customerOutbound && "允许客户中继发起呼出",
    !trunk.plan?.mapCaller && "主叫号码变换",
  ].filter(Boolean).join("、");
}
