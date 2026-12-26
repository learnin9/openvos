import assert from "node:assert/strict";
import test from "node:test";
import type { CallRecord } from "../src/lib/access.ts";
import { callSteps, duration, failureInfo, outcome } from "../src/lib/call-analysis.ts";

const start = "2026-12-26T03:00:00Z", end = "2026-12-26T03:01:12Z";
const record: CallRecord = {
  id: "1", account: "A01", carrier: "GW", carrierAccountId: null, callId: "example",
  direction: "outbound", createdAt: start, caller: "1001", called: "9001", target: "GW",
  routeCalled: "001", sentCalled: "86001", answeredAt: null, endedAt: end, endedBy: "failed", sipCode: 480,
};

test("未匹配路由只显示实际执行的步骤，即使存在旧的出口字段也不推断送出", () => {
  const c = { ...record, rejected: true, failureReason: "out_route", sipCode: 404 };
  const flow = { steps: [{ stage: "接收被叫", detail: "9001 → 001" }], problem: "未匹配 001" };
  const rows = callSteps({ record: c, flow, relayedAt: null });
  assert.deepEqual(rows.map(r => r.stage), ["发起呼出", "接收被叫", "选路中止"]);
  assert.match(rows.at(-1)!.detail, /未匹配 001/);
  assert.equal(failureInfo(c)[2], "outbound");
});

test("同码响应区分本机原因和对端未知原因，旧话单没有转发回执", () => {
  assert.equal(outcome(record), "暂不可用");
  assert.equal(outcome({ ...record, failureReason: "offline" }), "话机离线");
  assert.equal(outcome({ ...record, failureReason: "over_limit" }), "并发已满");
  assert.equal(outcome({ ...record, sipCode: 503 }), "服务不可用");
  assert.equal(outcome({ ...record, sipCode: 503, failureReason: "media" }), "媒体分配失败");
  assert.deepEqual(callSteps({ record, flow: null, relayedAt: null }).map(r => r.stage),
    ["发起呼出", "路由号码", "路由目标", "计划送出", "呼叫失败"]);
});

test("提交转发不代表接听，取消、缺应答、已接听和挂断分别展示", () => {
  const pending = { ...record, endedBy: "", endedAt: null, sipCode: 0 };
  const stages = (c: CallRecord) => callSteps({ record: c, flow: { steps: [] }, relayedAt: start }).map(r => r.stage);
  assert.deepEqual(stages(pending), ["发起呼出", "送出号码", "提交转发", "等待结果"]);
  assert.equal(stages({ ...record, endedBy: "cancelled", sipCode: 487 }).at(-1), "呼叫取消");
  assert.equal(outcome({ ...record, endedBy: "caller", sipCode: 0 }), "缺少接听记录");
  const answered = { ...pending, answeredAt: start, sipCode: 200 };
  assert.equal(stages(answered).at(-1), "已接听");
  const completed = { ...answered, endedAt: end, endedBy: "callee" };
  assert.equal(duration(completed), "72 秒");
  assert.equal(outcome(completed), "被叫挂断");
  assert.equal(stages(completed).at(-1), "通话结束");
});
