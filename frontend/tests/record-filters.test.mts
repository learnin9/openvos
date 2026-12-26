import assert from "node:assert/strict";
import test from "node:test";

import { amountInMicros, matchesAmount, normalizeIP, overviewRecords, relatedRecords } from "../src/lib/record-filters.ts";
import type { Access } from "../src/lib/access.ts";

const data = {
  accounts: [{ id: "1", code: "A01" }, { id: "2", code: "A02", closed: true }],
  trunks: [{ id: "3", code: "PBX", kind: "customer", accountId: "1" }, { id: "4", code: "GW", kind: "carrier" }],
  extensions: [{ id: "5", username: "001", domain: "example.test", accountId: "1" }],
  mappings: [
    { id: "6", accountId: "9", customerId: "3", extensionId: "7" },
    { id: "7", accountId: "9", customerId: "8", extensionId: "5", needsReview: true },
    { id: "8", accountId: "1", customerId: "8", extensionId: "9" },
    { id: "9", accountId: "9", customerId: "8", extensionId: "9" },
  ],
} as Access;

test("总览按有效注册筛选分机，状态未知和零注册分别处理", () => {
  const phones = { ...data, extensions: [
    { ...data.extensions[0], online: true, enabled: false }, { ...data.extensions[0], id: "6", online: false },
  ] };
  assert.deepEqual(overviewRecords(phones, "extensions", "registered")?.data?.extensions.map(e => e.id), ["5"]);
  assert.deepEqual(overviewRecords(phones, "extensions", "registered", undefined, true), { label: "已注册分机" });
  assert.deepEqual(overviewRecords(data, "extensions", "registered")?.data?.extensions, []);
  assert.equal(overviewRecords(phones, "extensions", "carrier"), undefined);
  assert.equal(phones.extensions.length, 2);
});

test("总览注册中继仅包含有方向开启且已注册的动态中继，角色联查包含全部配置", () => {
  const customer = { ...data.trunks[0], accessMode: "dynamic" as const, allowReceive: true, allowSend: false };
  const carrier = { ...data.trunks[1], accessMode: "dynamic" as const, allowReceive: false, allowSend: true };
  const trunks = { ...data, trunks: [customer, carrier, { ...customer, id: "5", allowReceive: false },
    { ...carrier, id: "6", accessMode: "fixed" as const }, { ...carrier, id: "7" }] };
  const location = { registration: { ip: "192.0.2.1", port: 5060, proto: "udp", registeredAt: 0, expiresAt: 100 } };
  const status = { "3": location, "4": location, "5": location, "6": location };
  assert.deepEqual(overviewRecords(trunks, "trunks", "registered", status)?.data?.trunks.map(t => t.id), ["3", "4"]);
  assert.deepEqual(overviewRecords(trunks, "trunks", "registered", {})?.data?.trunks, []);
  assert.deepEqual(overviewRecords(trunks, "trunks", "registered"), { label: "已注册中继" });
  assert.deepEqual(overviewRecords(trunks, "trunks", "registered", null, true), { label: "已注册中继" });
  assert.deepEqual(overviewRecords(trunks, "trunks", "customer", null, true)?.data?.trunks.map(t => t.id), ["3", "5"]);
  assert.deepEqual(overviewRecords(trunks, "trunks", "carrier")?.data?.trunks.map(t => t.id), ["4", "6", "7"]);
  assert.equal(overviewRecords(trunks, "trunks", "unknown"), undefined);
  assert.equal(overviewRecords(trunks, "accounts", "registered"), undefined);
});

test("关联视图包含跨账户和待核对映射，保留全量数据供编辑器查重", () => {
  const account = relatedRecords(data, "mappings", "accounts/1");
  assert.deepEqual(account.data.mappings.map(m => m.id), ["6", "7", "8"]);
  assert.equal(account.label, "账户 A01");
  assert.equal(account.defaults, undefined);
  const phone = relatedRecords(data, "mappings", "extensions/5");
  assert.deepEqual(phone.data.mappings.map(m => m.id), ["7"]);
  assert.equal(phone.label, "话机 001@example.test");
  assert.deepEqual(phone.defaults, { extensionId: "5" });
  assert.deepEqual(relatedRecords(data, "mappings", "trunks/3").defaults, { customerId: "3" });
  assert.equal(data.mappings.length, 4);
});

test("只有有效关联才预填新增表单，不预选已注销账户或运营商中继", () => {
  assert.deepEqual(relatedRecords(data, "extensions", "accounts/1").defaults, { accountId: "1" });
  assert.deepEqual(relatedRecords(data, "trunks", "accounts/1").data.trunks.map(t => t.id), ["3"]);
  assert.equal(relatedRecords(data, "extensions", "accounts/2").defaults, undefined);
  assert.equal(relatedRecords(data, "mappings", "trunks/4").defaults, undefined);
  assert.equal(relatedRecords(data, "mappings", "extensions/99").defaults, undefined);
  assert.equal(relatedRecords(data, "trunks", "accounts/1/2").data, data);
  assert.equal(relatedRecords(data, "rates", "accounts/1").data, data);
});

test("金额条件支持负数和六位小数，拒绝空值和无效格式", () => {
  assert.equal(amountInMicros(" -.5 "), -500_000n);
  assert.equal(amountInMicros("0"), 0n);
  assert.equal(amountInMicros("0.000001"), 1n);
  for (const input of ["", "-", ".", "1e3", "2.0000001"]) {
    assert.equal(amountInMicros(input), null, input);
  }
});

test("金额比较精确到微元，等于阈值的记录不匹配大小条件", () => {
  const threshold = amountInMicros("9223372036854.775806");
  assert.equal(matchesAmount("9223372036854.775807", "gt", threshold), true);
  assert.equal(matchesAmount("9223372036854.775805", "lt", threshold), true);
  assert.equal(matchesAmount("9223372036854.775806", "gt", threshold), false);
  assert.equal(matchesAmount("9223372036854.775806", "lt", threshold), false);
  assert.equal(matchesAmount("-0.000001", "lt", 0n), true);
  assert.equal(matchesAmount("0", "lt", null), true);
});

test("对端查询规范化完整 IPv4 和 IPv6，拒绝前缀或端口", () => {
  assert.equal(normalizeIP(" 192.0.2.1 "), "192.0.2.1");
  assert.equal(normalizeIP("[2001:0DB8:0:0:0:0:0:20]"), "2001:db8::20");
  assert.equal(normalizeIP("::ffff:192.0.2.1"), "192.0.2.1");
  for (const input of ["192.0.2", "192.0.2.256", "192.0.2.1:5060", "[2001:db8::20]:5060", "2001:::20", "localhost"]) {
    assert.equal(normalizeIP(input), null, input);
  }
});
