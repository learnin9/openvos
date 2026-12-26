import { useEffect, useState } from "react";
import { request } from "../lib/access";
import { dayHours, hourLabel, withThousands, type DashboardData } from "../lib/dashboard";
import { metrics, micros, money, percent, totalRows, type ReportRow } from "../lib/reports";

type Reader<T> = (signal: AbortSignal) => Promise<T>;
export const readOverview = (signal: AbortSignal) => request("dashboard", "GET", undefined, signal);
export const readLive = (signal: AbortSignal) => request("dashboard/live", "GET", undefined, signal);
export const readServices = (signal: AbortSignal) => request("system/status", "GET", undefined, signal);
export const readAlerts = (signal: AbortSignal) => request("dashboard/alerts", "GET", undefined, signal);
export const readAccess = (signal: AbortSignal) => request("dashboard/access", "GET", undefined, signal);

// 每个来源独立重试。隐藏窗口暂停，切回前台立即检查，不重叠发起同一请求。
export function useSnapshot<T>(read: Reader<T>, seconds: number) {
  const [result, setResult] = useState<{ data?: T; error?: string; retrying?: boolean }>({});
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer: number;
    let pending = false;
    async function refresh() {
      if (pending || controller.signal.aborted) return;
      window.clearTimeout(timer);
      if (document.hidden) return;
      pending = true;
      const requestController = new AbortController();
      const abort = () => requestController.abort();
      const timeout = window.setTimeout(abort, Math.min(seconds * 1000, 22000));
      controller.signal.addEventListener("abort", abort);
      try {
        const data = await read(requestController.signal);
        if (!controller.signal.aborted) setResult({ data });
      } catch (err) {
        if (!controller.signal.aborted) setResult({ error: requestController.signal.aborted ? "请求超时" : (err as Error).message });
      } finally {
        window.clearTimeout(timeout);
        controller.signal.removeEventListener("abort", abort);
        pending = false;
        if (!controller.signal.aborted) timer = window.setTimeout(refresh, seconds * 1000);
      }
    }
    void refresh();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [read, seconds, revision]);
  function retry() {
    if (result.retrying) return;
    setResult({ ...result, retrying: true });
    setRevision(n => n+1);
  }
  return { ...result, retry };
}

export function yuan(value: string) {
  return "¥" + withThousands(money(value));
}

export const count = (n: number) => n.toLocaleString("zh-CN");

export const clock = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
});

// 仅与昨日相同的完整小时比较，跳过未完成的当前小时、零基数和跨零的毛利。
function comparison(rows: ReportRow[], day: string, until: string, profit: boolean) {
  const period = (today: boolean) => totalRows(rows.filter(r => r.key.startsWith(day) === today && r.key.slice(11) < until));
  const amount = (row: ReportRow) => profit ? micros(row.profit) : BigInt(row.calls);
  const prev = amount(period(false)), now = amount(period(true));
  if (prev <= 0n || now < 0n) return "";
  return (now > prev ? "+" : "") + percent(now-prev, prev);
}

export function summarize(d: DashboardData) {
  if (!d.status.initialized || !d.status.checkedAt) return;
  const { length, complete } = dayHours(d.day, d.status.checkedAt);
  const today = (row: ReportRow) => row.key.startsWith(d.day);
  const incomplete = d.status.backfill || d.status.rebuild || d.status.delayed || d.status.lastError;
  if (!length || ((incomplete || d.status.pending) && !d.hours.some(today))) return;
  const traffic = totalRows(d.hours.filter(today));
  const finance = totalRows(d.outbound.filter(today));
  const at = hourLabel(complete);
  const compare = d.previousReady && complete > 0 && !incomplete;
  const cutoff = clock.format(new Date(d.status.checkedAt));
  const hours = Array.from({ length }, (_,i) => {
    const time = hourLabel(i);
    const key = d.day + " " + time;
    const volume = d.hours.find(row => row.key === key);
    const revenue = d.outbound.find(row => row.key === key);
    return { time, until: i < complete ? hourLabel(i+1) : cutoff, calls: volume?.calls ?? 0, answers: volume?.answered ?? 0,
      rate: volume ? percent(volume.answered, volume.calls) : "—",
      sale: revenue?.sale ?? "0", cost: revenue?.cost ?? "0", profit: revenue?.profit ?? "0" };
  });
  return { traffic, finance, hours, asr: percent(traffic.answered, traffic.calls),
    acd: metrics(traffic, traffic.calls).acd, margin: metrics(finance, finance.calls).margin,
    until: at, callsChange: compare && comparison(d.hours,d.day,at,false),
    profitChange: compare && comparison(d.outbound,d.day,at,true) };
}
export type OverviewTotals = NonNullable<ReturnType<typeof summarize>>;
