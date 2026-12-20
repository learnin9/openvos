import assert from "node:assert/strict";
import test from "node:test";

import { amountInMicros, matchesAmount, normalizeIP } from "../src/lib/record-filters.ts";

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
