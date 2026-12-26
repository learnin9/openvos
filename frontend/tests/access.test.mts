import assert from "node:assert/strict";
import test from "node:test";

import { groupLabel, request, sectionTitle, titles } from "../src/lib/access.ts";

test("sectionTitle 给管理类页面补后缀", () => {
  assert.equal(sectionTitle("accounts"), "账户管理");
  assert.equal(sectionTitle("extensions"), "话机管理");
  assert.equal(sectionTitle("trunks"), "中继管理");
  assert.equal(sectionTitle("calls"), "呼叫记录");
  assert.equal(sectionTitle("settings"), "系统设置");
  assert.equal(sectionTitle("rates"), "费率设置");
});

test("groupLabel 标注停用费率组", () => {
  assert.equal(groupLabel({ id: "1", name: "销售价", kind: "sale", enabled: true }), "销售价");
  assert.equal(groupLabel({ id: "2", name: "成本价", kind: "cost", enabled: false }), "成本价（已停用）");
});

test("titles 覆盖全部页面键", () => {
  const keys = ["dashboard", "accounts", "extensions", "trunks", "inbound", "outbound", "mappings", "rates",
    "carrierAccounts", "calls", "recharges", "traffic", "customerReport", "carrierReport", "finance", "failures",
    "reportManagement", "callMonitor", "sngrep", "auditLogs", "settings"];
  assert.deepEqual(Object.keys(titles).sort(), keys.sort());
});

type FetchCall = { url: string; init: RequestInit | undefined };

// 用可控的 fetch 替换全局实现，记录请求参数并按预设返回响应。
function withFetch(handler: (url: string, init: RequestInit | undefined) => Promise<Response>) {
  const calls: FetchCall[] = [];
  const original = globalThis.fetch;
  const originalWindow = (globalThis as { window?: unknown }).window;
  const dispatched: string[] = [];
  (globalThis as { window?: unknown }).window = {
    dispatchEvent(event: Event) {
      dispatched.push(event.type);
      return true;
    },
  } as unknown as Window & typeof globalThis;
  globalThis.fetch = (async (url: string | URL | Request, init?: RequestInit) => {
    const target = String(url);
    calls.push({ url: target, init });
    return handler(target, init);
  }) as typeof fetch;
  return {
    calls,
    dispatched,
    restore() {
      globalThis.fetch = original;
      if (originalWindow === undefined) {
        delete (globalThis as { window?: unknown }).window;
      } else {
        (globalThis as { window?: unknown }).window = originalWindow;
      }
    },
  };
}

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

test("request 带上接口前缀与请求头并解析 JSON", async () => {
  const ctx = withFetch(async () => jsonResponse({ code: "A01" }));
  try {
    const result = await request("access");
    assert.deepEqual(result, { code: "A01" });
    assert.equal(ctx.calls.length, 1);
    assert.equal(ctx.calls[0].url, "/api/access");
    const init = ctx.calls[0].init!;
    assert.equal(init.method, "GET");
    assert.equal(init.cache, "no-store");
    const headers = init.headers as Record<string, string>;
    assert.equal(headers["X-OpenVOS"], "1");
    assert.equal(headers["Content-Type"], "application/json");
  } finally {
    ctx.restore();
  }
});

test("request 透传 480 话单的失败原因字段", async () => {
  const rows = [{
    id: "1", sipCode: 480, failureReason: "over_limit", endedBy: "failed",
    answeredAt: null, endedAt: "2026-12-19T10:00:00Z",
  }];
  const ctx = withFetch(async () => jsonResponse({ rows, more: false }));
  try {
    const result = await request("calls?direction=inbound") as { rows: typeof rows };
    assert.equal(result.rows[0].failureReason, "over_limit");
    assert.equal(result.rows[0].sipCode, 480);
  } finally {
    ctx.restore();
  }
});

test("request 在非 200/202 成功状态返回 undefined", async () => {
  const ctx = withFetch(async () => new Response(null, { status: 204 }));
  try {
    const result = await request("access/1", "PUT", { code: "X" });
    assert.equal(result, undefined);
    assert.equal(ctx.calls[0].init!.method, "PUT");
  } finally {
    ctx.restore();
  }
});

test("request 遇到封禁提示时带上解封时间", async () => {
  const ctx = withFetch(async () => jsonResponse({ error: "尝试过多", retryAfter: 30 }, 429));
  try {
    await assert.rejects(() => request("auth/login", "POST", {}), (err: Error) => {
      assert.match(err.message, /尝试过多/);
      assert.match(err.message, /预计解封时间/);
      return true;
    });
    assert.deepEqual(ctx.dispatched, []);
  } finally {
    ctx.restore();
  }
});

test("request 在 401 时通知会话过期", async () => {
  const ctx = withFetch(async () => jsonResponse({ error: "未登录" }, 401));
  try {
    await assert.rejects(() => request("access"), /未登录/);
    assert.deepEqual(ctx.dispatched, ["session-expired"]);
  } finally {
    ctx.restore();
  }
});

test("request 对登录接口的 401 不触发会话过期", async () => {
  const ctx = withFetch(async () => jsonResponse({ error: "密码错误" }, 401));
  try {
    await assert.rejects(() => request("auth/login", "POST", {}), /密码错误/);
    assert.deepEqual(ctx.dispatched, []);
  } finally {
    ctx.restore();
  }
});

test("登录检查仅把 401 视为未登录，服务异常允许重试", async () => {
  let status = 401;
  const ctx = withFetch(async () => jsonResponse({ error: "暂不可用" }, status));
  try {
    assert.equal(await request("auth/session"), null);
    status = 503;
    await assert.rejects(() => request("auth/session"), /暂不可用/);
    assert.deepEqual(ctx.dispatched, []);
  } finally {
    ctx.restore();
  }
});

test("主动取消读取时保留取消信号，写入中断时提示先核对且不自动重发", async () => {
  const ctx = withFetch(async (_, init) => {
    init?.signal?.throwIfAborted();
    throw new TypeError("Failed to fetch");
  });
  try {
    await assert.rejects(() => request("access", "GET", undefined, AbortSignal.abort()), { name: "AbortError" });
    await assert.rejects(() => request("access"), /请检查网络/);
    await assert.rejects(() => request("recharges", "POST", {}), /结果未知.*先核对/);
    assert.equal(ctx.calls.length, 3);
  } finally {
    ctx.restore();
  }
});

test("request 在响应无错误体时使用默认提示", async () => {
  const ctx = withFetch(async () => new Response("gateway down", { status: 503 }));
  try {
    await assert.rejects(() => request("access"), /管理接口不可用/);
  } finally {
    ctx.restore();
  }
});
