import { reasons } from "./call-analysis.ts";

export type ReportGroup = "hour" | "day" | "month" | "customer" | "carrier" | "pair" | "trunk" | "failure";
const counts = ["calls", "answered", "failed", "ongoing", "review", "completed", "durationMs", "saleSeconds", "costSeconds"] as const;
const amounts = ["sale", "cost", "profit", "customerDebit", "carrierDebit"] as const;
export type ReportRow = { key: string; subKey: string } & Record<typeof counts[number], number> & Record<typeof amounts[number], string>;

export const presets = ["今天", "昨天", "近 7 天", "本月", "上月"] as const;
export function reportDates(preset: string, now = new Date()) {
  const local = new Date(now.getTime() + 8 * 3600000);
  const start = new Date(local), end = new Date(local);
  if (preset === "昨天") {
    start.setUTCDate(start.getUTCDate() - 1);
    end.setTime(start.getTime());
  } else if (preset === "近 7 天") start.setUTCDate(start.getUTCDate() - 6);
  else if (preset === "本月") start.setUTCDate(1);
  else if (preset === "上月") {
    end.setUTCDate(0);
    start.setTime(end.getTime());
    start.setUTCDate(1);
  }
  return { startDate: start.toISOString().slice(0, 10), endDate: end.toISOString().slice(0, 10) };
}

// 日志保留天数包含北京时间当天，返回仍可查询的第一天。
export function retentionCutoff(days: number, now = new Date()) {
  const cutoff = new Date(reportDates("今天", now).startDate);
  cutoff.setUTCDate(cutoff.getUTCDate() + 1 - days);
  return cutoff.toISOString().slice(0, 10);
}

// 所有金额的合计、排序和毛利率都按整数微元处理，支持合计超过 int64。
export function micros(value: string) {
  const [whole, fraction = ""] = value.split(".");
  return BigInt(whole + fraction.padEnd(6, "0"));
}

function decimal(value: bigint, scale: number) {
  const digits = (value < 0n ? -value : value).toString().padStart(scale + 1, "0");
  return (value < 0n ? "-" : "") + digits.slice(0, -scale) + "." + digits.slice(-scale);
}

export function money(value: string) {
  return decimal(micros(value), 6).replace(/(\.\d{2}\d*?)0+$/, "$1");
}

export function percent(numerator: number | bigint, denominator: number | bigint) {
  const n = BigInt(numerator), d = BigInt(denominator);
  if (!d) return "—";
  const rounded = ((n < 0n ? -n : n) * 10000n + d / 2n) / d;
  return decimal(n < 0n ? -rounded : rounded, 2) + "%";
}

export function totalRows(rows: ReportRow[]): ReportRow {
  const total = { key: "合计", subKey: "" } as ReportRow;
  for (const field of counts) total[field] = rows.reduce((sum, row) => sum + row[field], 0);
  for (const field of amounts) total[field] = decimal(rows.reduce((sum, row) => sum + micros(row[field]), 0n), 6);
  return total;
}

export function failureName(row: ReportRow) {
  if (row.subKey === "cancelled") return "主叫取消";
  if (Object.hasOwn(reasons, row.subKey)) return reasons[row.subKey][0];
  const names: Record<string, string> = { 403: "禁止呼叫", 404: "未找到目标", 408: "请求超时", 480: "暂时不可用",
    484: "号码不完整", 486: "被叫忙", 487: "请求终止", 488: "媒体协商失败", 500: "服务器错误",
    502: "网关错误", 503: "服务不可用", 504: "网关超时", 600: "全忙", 603: "拒接" };
  return names[row.key] ?? "其他失败";
}

// 静默丢弃的固定中继请求没有响应码，保留原始分组键用于联查。
export function failureLabel(row: ReportRow) {
  return (row.key === "0" ? "未返回响应" : row.key) + " · " + failureName(row);
}

// 汇总比例必须使用原始计数重新计算，未结束的应答不参与 ACD。
export function metrics(row: ReportRow, allCalls: number) {
  return {
    calls: String(row.calls), answered: String(row.answered), failed: String(row.failed),
    ongoing: String(row.ongoing), review: String(row.review),
    asr: percent(row.answered, row.calls), share: percent(row.calls, allCalls),
    acd: row.completed ? (row.durationMs / row.completed / 1000).toFixed(2) : "—",
    minutes: (row.durationMs / 60000).toFixed(2),
    saleSeconds: String(row.saleSeconds), costSeconds: String(row.costSeconds),
    sale: money(row.sale), cost: money(row.cost), profit: money(row.profit),
    margin: percent(micros(row.profit), micros(row.sale)),
    customerDebit: money(row.customerDebit), carrierDebit: money(row.carrierDebit),
  };
}

export type Metric = keyof ReturnType<typeof metrics>;
export const labels: Record<Metric, string> = {
  calls: "呼叫量", answered: "应答量", failed: "失败及取消", ongoing: "未结束", review: "待核对",
  asr: "应答率", acd: "ACD（秒）", minutes: "通话分钟", share: "占比",
  saleSeconds: "客户计费秒", costSeconds: "上家计费秒", sale: "应收（元）", cost: "成本（元）",
  profit: "毛利（元）", margin: "毛利率", customerDebit: "客户实扣（元）", carrierDebit: "上家实扣（元）",
};

// 文本列可能包含外部名称，避免被电子表格当作公式。数值列保留负毛利。
export function reportCSV(header: string[], rows: string[][], textColumns: number) {
  return "\ufeff" + [header, ...rows].map(row => row.map((field, index) => {
    const value = index < textColumns && /^(?:\s*[=+@-]|[\t\r\n])/.test(field) ? "'" + field : field;
    return '"' + value.replaceAll('"', '""') + '"';
  }).join(",")).join("\r\n") + "\r\n";
}
