import type { ReportStatus } from "./access";
import type { ReportRow } from "./reports";

export type DashboardData = {
  day: string;
  observedAt: string;
  status: ReportStatus;
  previousReady: boolean;
  hours: ReportRow[];
  outbound: ReportRow[];
  customers: { name: string; code: string; calls: number }[];
  failures: ReportRow[];
  losses: { carrier: string; profit: string; total: number }[];
};

type BalanceAlert = { name: string; code: string; balance: string; threshold: string; total: number };
export type DashboardAlerts = {
  customers: BalanceAlert[]; carriers: BalanceAlert[];
  failed: number; trunks: string[]; unknown: number;
};

export type DashboardAccess = {
  extensions: number;
  registeredExtensions: number | null;
  registeredTrunks: number | null;
  customerTrunks: number;
  dynamicCustomers: number;
  carrierTrunks: number;
  dynamicCarriers: number;
};

export type SystemCapacity = { total: number; used: number; available: number };
export type DashboardSystem = {
  observedAt: string;
  system: { name: string; kernel: string; arch: string; hostname: string; logicalCpus: number };
  cpuPercent: number | null;
  load: [number, number, number] | null;
  memory: SystemCapacity | null;
  disk: (SystemCapacity & { path: string }) | null;
  network: { name: string; rxBitsPerSec: number | null; txBitsPerSec: number | null }[] | null;
  process: { builtAt: string | null; startedAt: string; uptimeSeconds: number; residentBytes: number | null };
  go: { version: string; heapBytes: number; heapGoal: number; gcCycles: number; goroutines: number };
};

// 由服务端的北京时间日期及检查边界决定横轴，不把尚未到来的小时补成零。
export function dayHours(day: string, checkedAt: string) {
  const start = Date.parse(day + "T00:00:00+08:00");
  const hours = Math.max(0, Math.min(24, (Date.parse(checkedAt) - start) / 3600000));
  return { length: Math.ceil(hours), complete: Math.floor(hours) };
}

export function hourLabel(hour: number) {
  return String(hour).padStart(2, "0") + ":00";
}

export function withThousands(value: string) {
  const [whole, fraction] = value.split(".");
  return whole.replace(/\B(?=(\d{3})+(?!\d))/g, ",") + (fraction ? "." + fraction : "");
}

export type Slice = { name: string; count: number; code?: string; row?: ReportRow };

// 保留前五名，剩余数量按平台合计计算，避免把前五名当作所有客户。
export function customerSlices(customers: DashboardData["customers"], total: number): Slice[] {
  const top = customers.filter(c => c.calls > 0).map(c => ({ name: c.name || c.code || "未知客户", count: c.calls, code: c.code }));
  const remaining = total - top.reduce((sum, item) => sum + item.count, 0);
  return remaining > 0 ? [...top, { name: "其他客户", count: remaining }] : top;
}

export function failureSlices(rows: ReportRow[], name: (row: ReportRow) => string): Slice[] {
  const sorted = rows.filter(row => row.failed > 0).sort((a,b) => b.failed - a.failed);
  const top: Slice[] = sorted.slice(0, 4).map(row => ({ name: name(row), count: row.failed, row }));
  if (sorted.length > 4) {
    top.splice(3, 1, { name: "其余原因", count: sorted.slice(3).reduce((sum, row) => sum + row.failed, 0) });
  }
  return top;
}

// 并排的每一列按通话量分宽，列内按通话量分高。过小的块改为列表显示。
export function treeColumns(items: Slice[], total: number) {
  const n = Math.min(items.length, Math.max(2, Math.ceil(items.length / 2)));
  const single = 2 * n - items.length;
  const columns = items.slice(0, n).map((item, i) => {
    const rows = i < single ? [item] : [item, items[n + i - single]];
    return { rows, weight: rows.reduce((sum, row) => sum + row.count, 0) };
  });
  if (columns.some(col => col.weight < total * 0.2 || col.rows.some(row => row.count < Math.max(total * 0.055, col.weight * 0.29)))) return [];
  return columns;
}
