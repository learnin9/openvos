import assert from "node:assert/strict";
import test from "node:test";
import { customerSlices, dayHours, failureSlices, hourLabel, treeColumns, withThousands } from "../src/lib/dashboard.ts";
import type { ReportRow } from "../src/lib/reports.ts";

test("北京零点切换日期，当前不完整的小时只计入横轴", () => {
  const day = "2024-03-01";
  assert.deepEqual(dayHours(day, "2024-02-29T15:59:00Z"), { length: 0, complete: 0 });
  assert.deepEqual(dayHours(day, "2024-02-29T16:00:00Z"), { length: 0, complete: 0 });
  assert.deepEqual(dayHours(day, "2024-02-29T16:01:00Z"), { length: 1, complete: 0 });
  assert.deepEqual(dayHours(day, "2024-02-29T17:00:00Z"), { length: 1, complete: 1 });
  assert.deepEqual(dayHours(day, "2024-03-01T15:59:00Z"), { length: 24, complete: 23 });
  assert.deepEqual(dayHours(day, "2024-03-01T17:00:00Z"), { length: 24, complete: 24 });
  assert.equal(hourLabel(0), "00:00");
  assert.equal(hourLabel(24), "24:00");
});

test("金额分隔不转为浮点，保留负号和微元", () => {
  assert.equal(withThousands("-12345678901234567890.000001"), "-12,345,678,901,234,567,890.000001");
  assert.equal(withThousands("-0.000001"), "-0.000001");
  assert.equal(withThousands("0.00"), "0.00");
  assert.equal(withThousands("1000"), "1,000");
});

const customers = (counts: number[]) => counts.map((calls, i) => ({ code: "C" + i, name: "", calls }));

test("客户分布以平台话务量为分母，保留头部客户和余量", () => {
  const items = customerSlices(customers([30, 18, 15, 14, 13]), 100);
  assert.deepEqual(items.map(i => i.count), [30, 18, 15, 14, 13, 10]);
  assert.equal(items[0].name, "C0");
  assert.equal(items[5].name, "其他客户");
  const columns = treeColumns(items, 100);
  assert.deepEqual(columns.map(c => c.weight), [44, 31, 25]);
  assert.equal(new Set(columns.flatMap(c => c.rows)).size, 6);
  assert.deepEqual(customerSlices([], 0), []);
  assert.deepEqual(treeColumns([], 0), []);
});

test("奇数分块无遗漏，极小占比回退到列表且不吞掉第二名", () => {
  for (let n = 1; n <= 5; n++) {
    const items = customerSlices(customers(Array(n).fill(20)), 20 * n);
    const columns = treeColumns(items, 20 * n);
    assert.equal(new Set(columns.flatMap(c => c.rows)).size, n);
  }
  const skewed = customerSlices(customers([60, 39]), 100);
  assert.deepEqual(skewed.map(i => i.count), [60, 39, 1]);
  assert.deepEqual(treeColumns(skewed, 100), []);
});

test("失败环图按失败数排序，保留 SIP 子原因并精确合计其余原因", () => {
  const rows = [0, 6, 10, 5, 3, 2].map((failed, i) => ({ key: "480", subKey: String(i), failed } as ReportRow));
  const items = failureSlices(rows, row => row.subKey);
  assert.deepEqual(items.map(i => i.count), [10, 6, 5, 5]);
  assert.equal(items[0].row, rows[2]);
  assert.equal(items[3].row, undefined);
  assert.equal(items[3].name, "其余原因");
  assert.deepEqual(failureSlices([rows[0]], () => ""), []);
  assert.equal(failureSlices(rows.slice(1, 5), () => "")[3].row, rows[4]);
});
