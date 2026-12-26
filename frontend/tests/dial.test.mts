import assert from "node:assert/strict";
import test from "node:test";
import type { Extension, Mapping, Trunk } from "../src/lib/access.ts";
import { callerSetup, completeRow, dialRow, mappingConflicts, ruleText } from "../src/lib/dial.ts";

test("常用操作保留前导零，区分整号替换和添加前缀", () => {
  for (const [text, action] of [
    ["9:", "strip"], ["00:", "strip"], ["010:025", "replace"], ["*:0086*", "add"],
    ["025*:010", "whole"], ["*:0086", "whole"],
  ]) {
    const row = dialRow(text);
    assert.equal(row.action, action);
    assert.equal(ruleText(row), text);
  }
});

test("替换前缀缺少目标时不能误用删除规则试验或转为文本", () => {
  assert.equal(completeRow({ action: "replace", from: "9", to: "" }), false);
  assert.equal(completeRow({ action: "strip", from: "9", to: "" }), true);
  assert.equal(completeRow({ action: "whole", from: "", to: "0" }), true);
  assert.equal(completeRow({ action: "add", from: "", to: "00a" }), false);
});

test("文本切换保留高级规则、空行、空格、顺序和未完成输入", () => {
  const raw = "0134:$$$\n13E9:8613\n\n 9: \n0??8431:8431\n1G2:1\n025*:010*\n9：\n";
  const rows = raw.split("\n").map(dialRow);
  assert.ok(rows.every(row => row.action === "text"));
  assert.equal(rows.map(ruleText).join("\n"), raw);
});

const phone = { id: "11", accountId: "5", username: "001" } as Extension;
const mapping: Mapping = { id: "3", extensionId: "11", accountId: "5", username: "001",
  customerId: "7", caller: "088", called: "0086", note: "", enabled: false, needsReview: true };

test("停用和待核对的映射仍占用中继主叫、话机及同账户同号，编辑本行除外", () => {
  const free = { caller: undefined, phone: undefined };
  assert.deepEqual(mappingConflicts([mapping], "3", "7", "088", phone), free);
  assert.deepEqual(mappingConflicts([mapping], undefined, "7", "088", phone), { caller: mapping, phone: mapping });
  assert.equal(mappingConflicts([mapping], "4", "8", "088", { ...phone, id: "12" }).phone, mapping);
  assert.equal(mappingConflicts([mapping], "4", "8", "088", { ...phone, username: "002" }).phone, mapping);
  assert.deepEqual(mappingConflicts([mapping], "4", "8", "088", { ...phone, id: "12", accountId: "6" }), free);
  assert.deepEqual(mappingConflicts([mapping], "4", "7", "88"), free);
});

test("客户中继的主叫映射需同时开启接收、主动呼出和主叫变换", () => {
  const t = { allowReceive: true, plan: { customerOutbound: true, mapCaller: true } } as Trunk;
  assert.equal(callerSetup(t), "");
  assert.equal(callerSetup({ ...t, allowReceive: false }), "允许接收");
  assert.equal(callerSetup({ ...t, plan: { mapCaller: true } }), "允许客户中继发起呼出");
  assert.equal(callerSetup({ ...t, plan: { customerOutbound: true } }), "主叫号码变换");
});
