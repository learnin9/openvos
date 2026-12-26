import assert from "node:assert/strict";
import test from "node:test";
import { failureLabel, failureName, metrics, money, percent, reportCSV, reportDates, retentionCutoff, totalRows } from "../src/lib/reports.ts";

test("北京时间跨年、跨月、闰日选取完整日期", () => {
  const midnight = new Date("2024-12-31T16:00:00Z");
  assert.deepEqual(reportDates("今天", midnight), { startDate: "2025-01-01", endDate: "2025-01-01" });
  assert.deepEqual(reportDates("昨天", midnight), { startDate: "2024-12-31", endDate: "2024-12-31" });
  assert.deepEqual(reportDates("近 7 天", midnight), { startDate: "2024-12-26", endDate: "2025-01-01" });
  assert.deepEqual(reportDates("上月", new Date("2024-03-30")), { startDate: "2024-02-01", endDate: "2024-02-29" });
});

test("日志保留期含北京时间当天，跨年和闰日不多减一天", () => {
  const midnight = new Date("2024-12-31T16:00:00Z");
  assert.equal(retentionCutoff(1, midnight), "2025-01-01");
  assert.equal(retentionCutoff(2, midnight), "2024-12-31");
  assert.equal(retentionCutoff(2, new Date("2024-02-29T16:00:00Z")), "2024-02-29");
  assert.equal(retentionCutoff(90, new Date("2024-03-30T15:59:59Z")), "2024-01-01");
});

test("精确加总六位小数、超过 int64 的金额和单独的实扣流水", () => {
  const zero = totalRows([]);
  const total = totalRows([
    { ...zero, sale: "9223372036854.775807", cost: "0.000001", profit: "9223372036854.775806", carrierDebit: "0.000001" },
    { ...zero, sale: "0.000001", cost: "0.100000", profit: "-0.099999" },
  ]);
  assert.equal(total.sale, "9223372036854.775808");
  assert.equal(total.cost, "0.100001");
  assert.equal(total.profit, "9223372036854.675807");
  assert.equal(total.carrierDebit, "0.000001");
});

test("金额至少显示两位小数，仅去掉多余尾零，保留微元与大额精度", () => {
  assert.equal(money("0"), "0.00");
  assert.equal(money("100"), "100.00");
  assert.equal(money("12.3"), "12.30");
  assert.equal(money("0.000001"), "0.000001");
  assert.equal(money("-0.000001"), "-0.000001");
  assert.equal(money("100.100000"), "100.10");
  assert.equal(money("-1.230100"), "-1.2301");
  assert.equal(money("9223372036854.775807"), "9223372036854.775807");
});

test("按总数计算应答率与毛利率，未结束应答不计入 ACD", () => {
  const zero = totalRows([]);
  const sum = totalRows([
    { ...zero, calls: 10, answered: 5, completed: 4, durationMs: 5600, sale: "1", profit: "0.3" },
    { ...zero, calls: 1, answered: 1, completed: 1, durationMs: 0, sale: "2", profit: "-1" },
  ]);
  const data = metrics(sum, sum.calls);
  assert.equal(data.asr, "54.55%");
  assert.equal(data.acd, "1.12");
  assert.equal(data.margin, "-23.33%");
  assert.equal(percent(-1n, 32n), "-3.13%");
  assert.equal(metrics(zero, 0).acd, "—");
  assert.equal(metrics(zero, 0).asr, "—");
  assert.equal(metrics({ ...zero, profit: "-0.1" }, 0).margin, "—");
});

test("失败原因区分本地 480 和普通 480，区分主动取消和普通 487", () => {
  const row = { ...totalRows([]), key: "480" };
  assert.equal(failureName(row), "暂时不可用");
  assert.equal(failureName({ ...row, subKey: "offline" }), "话机离线");
  assert.equal(failureName({ ...row, subKey: "over_limit" }), "并发已满");
  assert.equal(failureName({ ...row, key: "487", subKey: "cancelled" }), "主叫取消");
  assert.equal(failureName({ ...row, key: "487" }), "请求终止");
});

test("三通拒绝计入话务、失败和应答率分母，同码区分原因且静默丢弃不显示 SIP 0", () => {
  const row = { ...totalRows([]), key: "404", calls: 1, failed: 1 };
  const rows = [{ ...row, subKey: "out_route" }, { ...row, subKey: "route_off" },
    { ...row, key: "0", subKey: "outbound_off" }];
  assert.deepEqual(rows.map(failureLabel), ["404 · 未匹配呼出路由", "404 · 路由已停用", "未返回响应 · 中继呼出关闭"]);
  const data = metrics(totalRows(rows), 3);
  assert.equal(data.calls, "3");
  assert.equal(data.failed, "3");
  assert.equal(data.asr, "0.00%");
  assert.equal(data.acd, "—");
  assert.equal(metrics(totalRows([...rows, { ...row, failed: 0, answered: 1 }]), 4).asr, "25.00%");
});

test("CSV 防止文本公式，保留负毛利和引号", () => {
  const csv = reportCSV(["账户", "毛利"], [[' =1,"ABC"', "-0.000001"]], 1);
  assert.equal(csv, '\ufeff"账户","毛利"\r\n"\' =1,""ABC""","-0.000001"\r\n');
});
