export type Account = {
  closed?: boolean;
  balance: string;
  creditLimit: string;
  monthlyMinimum: string;
  monthlyMinimumActive: string;
  monthlyMinimumDue: string | null;
  monthlyMinimumHold: boolean;
  rateGroupId: string | null;
  id: string; code: string; name: string; billingMode: "prepaid" | "postpaid"; enabled: boolean;
  email?: string; mobile?: string; company?: string;
};
export type MonthlyMinimumSettlement = {
  month: string; minimum: string; consumption: string; amount: string;
  balanceBefore: string; balanceAfter: string;
};
export type DialPlan = {
  inCaller?: string; inCalled?: string; outCaller?: string; outCalled?: string;
  customerOutbound?: boolean; mapCaller?: boolean; billExtension?: boolean; useExtension?: boolean;
  mapCalled?: boolean; costAfter?: boolean;
};
export type Mapping = {
  id: string; customerId: string; caller: string; extensionId: string; accountId: string;
  username: string; called: string; note: string; enabled: boolean; needsReview?: boolean;
};
export type Extension = {
  plan?: DialPlan;
  id: string; accountId: string; username: string; domain: string; online: boolean; enabled: boolean;
  maxCalls: number;
};
export type Trunk = {
  plan?: DialPlan;
  rateGroupId: string | null;
  carrierAccountId: string | null;
  id: string; code: string; accountId: string | null; kind: "carrier" | "customer";
  accessMode: "fixed" | "dynamic"; registerUser?: string; registerDomain?: string;
  sourceIp: string; sourcePort: number; sourceProto: string;
  gatewayIp: string; gatewayPort: number; gatewayProto: string;
  allowReceive: boolean; allowSend: boolean; maxCalls: number;
};
export type CarrierAccount = Pick<Account, "id" | "name" | "rateGroupId" | "balance" | "creditLimit" | "billingMode" | "enabled"> & {
  number: string; checkBalance: boolean; alertThreshold: string | null;
};
export type TrunkOptionsStatus = Record<string, {
  inbound?: "ok"; outbound?: "ok" | "failed";
  registration?: { ip: string; port: number; proto: string; registeredAt: number; expiresAt: number };
}>;
type Rule = { id: string; accountId: string; enabled: boolean };
export type Inbound = Rule & {
  sourceTrunkId: string; did: string; extensionId: string | null; targetTrunkId: string | null;
};
export type Outbound = Rule & { prefix: string; priority: number; targetTrunkId: string };
export type RateGroup = { id: string; name: string; kind: "sale" | "cost"; enabled: boolean };
export type Rate = {
  id: string; groupId: string; calledPrefix: string; callerPrefix: string; enabled: boolean;
  firstSeconds: number; firstPrice: string; nextSeconds: number; nextPrice: string;
};
export type Binding = { id: string; code: string; kind: "account" | Trunk["kind"]; rateGroupId: string | null };
type Charge = { group: string; calledPrefix: string; callerPrefix: string; seconds: number; amount: string };
export type Quote = { sale: Charge; cost: Charge; profit: string };
type Debit = { createdAt: string; amount: string; balanceBefore: string; balanceAfter: string };
export type CallRecord = {
  id: string; createdAt: string; direction: "inbound" | "outbound"; account: string; carrier: string;
  caller: string; called: string; target: string; callId: string;
  answeredAt: string | null; endedAt: string | null; endedBy: string; sipCode: number;
  accountId?: string | null;
  failureReason?: string;
  rejected?: boolean;
  pricingIssue?: string;
  charges?: { saleSeconds: number; costSeconds: number; sale: string; cost: string; profit: string };
  debit?: Debit;
  carrierDebit?: Debit;
  carrierAccountId: string | null;
  carrierAccountName?: string;
  carrierAccountNumber?: string;
  trunkIp?: string;
  routeCaller?: string; routeCalled?: string; sentCaller?: string; sentCalled?: string;
};
export type CallAnalysis = {
  record: CallRecord;
  sourceTrunkId?: string;
  flow: { steps: { stage: string; detail: string }[]; problem?: string } | null;
  relayedAt: string | null;
};
export type CallTotals = { count: number; rated: number; sale: string; cost?: string; profit?: string };
export type Pagination = { page: number; pages: number; total: number };
export type CallExport = {
  id: string; state: "queued" | "running" | "ready" | "failed"; rows: number;
  format: "csv" | "pdf"; period: string; scope: "customer" | "carrier"; accountId: string; fileName?: string; error?: string;
};
export type Recharge = {
  id: string; createdAt: string; accountId?: string; carrierAccountId?: string; carrierName?: string; accountCode: string; reference: string;
  amount: string; balanceBefore: string; balanceAfter: string; operator: string; note: string;
};
export type HistoryPage<T> = { rows: T[]; more: boolean; pagination?: Pagination };
export type AuditEntry = {
  id: string; createdAt: string; finishedAt?: string; operator: string; ip: string;
  resource: string; action: string; targetId?: string; targetLabel?: string; detail: string; status: number;
};
export type Access = {
  mappings: Mapping[];
  accounts: Account[]; extensions: Extension[]; trunks: Trunk[]; inbound: Inbound[]; outbound: Outbound[];
  rateGroups: RateGroup[]; rates: Rate[];
  carrierAccounts: CarrierAccount[];
};
export const initial: Access = { accounts: [], extensions: [], trunks: [], inbound: [], outbound: [], mappings: [], rateGroups: [], rates: [], carrierAccounts: [] };
export type AccessSection = Exclude<keyof Access, "rateGroups">;
export type Removable = Exclude<AccessSection, "rates" | "carrierAccounts">;
export type RemovalCheck = {
  label: string; revision: string; canClose?: boolean; closed?: boolean; balance?: string; unavailable?: boolean;
  blockers: { message: string; resource?: Removable; count?: number; deleteOnly?: boolean }[];
};
export type ReportStatus = {
  initialized: boolean; checkedAt: string | null; succeededAt: string | null;
  pending: number; backfill: number; rebuild: number; delayed: boolean; lastError?: string;
};
export const reportTitles = { traffic: "话务总览", customerReport: "客户报表", carrierReport: "运营商报表", finance: "收支报表", failures: "失败分析", reportManagement: "报表管理" };
export type ReportSection = keyof typeof reportTitles;
export type Section = AccessSection | "dashboard" | "calls" | "recharges" | "callMonitor" | "sngrep" | "auditLogs" | "settings" | ReportSection;
export const titles = { dashboard: "运营总览", accounts: "账户", extensions: "话机", trunks: "中继", inbound: "呼入路由", outbound: "呼出路由", mappings: "号码变换", rates: "费率设置", carrierAccounts: "运营商结算账户", calls: "呼叫记录", recharges: "充值流水", ...reportTitles, callMonitor: "呼叫监控", sngrep: "信令跟踪", auditLogs: "系统日志", settings: "系统设置" };
export function isReport(section: Section): section is ReportSection {
  return Object.hasOwn(reportTitles, section);
}
export function sectionTitle(section: Section) {
  return titles[section] + (["accounts", "extensions", "trunks"].includes(section) ? "管理" : "");
}
export function groupLabel(group: RateGroup) {
  return group.name + (group.enabled ? "" : "（已停用）");
}
type Numbers = { caller: string; called: string };
export type DialResult = { number: string; line: number; rule: string };
export type Match = { code: string; prefix: string; priority: number; account: string;
  original: Numbers; route: Numbers; sent: Numbers; costAfter: boolean;
  details?: {
    received?: Numbers; mapCaller?: boolean; callerMappingId?: string; mappedCaller?: string; billExtension?: boolean;
    useExtension?: boolean; mapCalled?: boolean; calledMappingId?: string; mappedCalled?: string;
  };
};
export type Session = { username: string; mustChange: boolean };
export type Captcha = { id: string; image: string };
export type ServiceStatus = { opensips: boolean; rtpengine: boolean; database: boolean };
export type SngrepStatus = { enabled: boolean; available: boolean; busy: boolean };
export type ServiceConfig = { content: string; revision: string };
export type OpenSIPSMemory = { sharedMB: number; packageMB: number; revision: string };
export type ConfigurableService = "opensips" | "rtpengine";
type ServiceConfigPath = `system/${ConfigurableService}-config`;
export type NotificationSettings = {
  smtp: { host: string; port: number; mode: "tls" | "starttls"; username: string; from: string; passwordSet: boolean };
  wecom: { enabled: boolean; configured: boolean };
};
export type LiveCalls = {
  connected: number | null; early: number | null; more: boolean; pagination?: Pagination;
  calls: { id: string; callId: string; caller: string; callee: string; direction?: "inbound" | "outbound";
    status: "connected" | "ringing"; startedAt?: string; answeredAt?: string }[];
};

export function request(path: "auth/session"): Promise<Session | null>;
export function request(path: "auth/captcha"): Promise<Captcha>;
export function request(path: "auth/login" | "auth/password", method: "POST", body: object): Promise<Session>;
export function request(path: "access", method?: "GET", body?: undefined, signal?: AbortSignal): Promise<Access>;
export function request(path: `${Removable}/${string}/delete-check`, method: "GET", body: undefined, signal: AbortSignal): Promise<RemovalCheck>;
export function request(path: `${Removable}/${string}`, method: "DELETE"): Promise<void>;
export function request(path: "extensions/online", method: "GET", body: undefined, signal: AbortSignal): Promise<string[]>;
export function request(path: "trunks/options", method: "GET", body: undefined, signal: AbortSignal): Promise<TrunkOptionsStatus>;
export function request(path: "system/status"): Promise<ServiceStatus>;
export function request(path: "system/status", method: "GET", body: undefined, signal: AbortSignal): Promise<ServiceStatus>;
export function request(path: "dashboard", method: "GET", body: undefined, signal: AbortSignal): Promise<import("./dashboard").DashboardData>;
export function request(path: "dashboard/alerts", method: "GET", body: undefined, signal: AbortSignal): Promise<import("./dashboard").DashboardAlerts>;
export function request(path: "dashboard/access", method: "GET", body: undefined, signal: AbortSignal): Promise<import("./dashboard").DashboardAccess>;
export function request(path: "dashboard/system", method: "GET", body: undefined, signal: AbortSignal): Promise<import("./dashboard").DashboardSystem>;
export function request(path: "dashboard/live", method: "GET", body: undefined, signal: AbortSignal): Promise<Pick<LiveCalls, "connected" | "early">>;
export function request(path: "system/sngrep"): Promise<SngrepStatus>;
export function request(path: ServiceConfigPath): Promise<ServiceConfig>;
export function request(path: `${ServiceConfigPath}/test`, method: "POST", body: ServiceConfig): Promise<{ token: string }>;
export function request(path: `${ServiceConfigPath}/restart`, method: "POST", body: { token: string }): Promise<ServiceConfig>;
export function request(path: "system/opensips-memory"): Promise<OpenSIPSMemory>;
export function request(path: "system/opensips-memory", method: "PUT", body: OpenSIPSMemory & { confirmed: true }): Promise<OpenSIPSMemory>;
export function request(path: "system/notifications"): Promise<NotificationSettings>;
export function request(path: "system/log-settings"): Promise<{ retentionDays: number }>;
export function request(path: `calls/live?${string}`, method: "GET", body: undefined, signal: AbortSignal): Promise<LiveCalls>;
export function request(path: "preview?numbers=1", method: "POST", body: object): Promise<Match>;
export function request(path: "preview/dial", method: "POST", body: { rules: string; number: string }, signal: AbortSignal): Promise<DialResult>;
export function request(path: "quote", method: "POST", body: object): Promise<Quote>;
export function request(path: `calls?${string}`, method: "GET", body: undefined, signal: AbortSignal): Promise<HistoryPage<CallRecord> & { totals?: CallTotals }>;
export function request(path: `calls/${string}/analysis`, method: "GET", body: undefined, signal: AbortSignal): Promise<CallAnalysis>;
export function request(path: `reports/calls?${string}`, method: "GET", body: undefined, signal: AbortSignal): Promise<{ rows: import("./reports").ReportRow[]; status: ReportStatus }>;
export function request(path: "reports/status", method: "GET", body: undefined, signal: AbortSignal): Promise<ReportStatus>;
export function request(path: "reports/rebuild", method: "POST", body: { date: string }): Promise<{ date: string }>;
export function request(path: `reports/calls/records?${string}`, method: "GET", body: undefined, signal: AbortSignal): Promise<HistoryPage<CallRecord>>;
export function request(path: "calls/exports", method: "GET", body: undefined, signal: AbortSignal): Promise<CallExport[]>;
export function request(path: `calls/exports?${string}`, method: "POST", body: object): Promise<CallExport>;
export function request(path: `recharges?${string}`, method: "GET", body: undefined, signal: AbortSignal): Promise<HistoryPage<Recharge>>;
export function request(path: `accounts/${string}/monthly-minimum`, method: "GET", body: undefined, signal: AbortSignal): Promise<MonthlyMinimumSettlement[]>;
export function request(path: `system/logs?${string}`, method: "GET", body: undefined, signal: AbortSignal): Promise<HistoryPage<AuditEntry>>;
export function request(path: "recharges", method: "POST", body: object): Promise<{ entry: Recharge; replayed: boolean }>;
export function request(path: string, method: "POST" | "PATCH" | "PUT", body: object): Promise<void>;
export async function request(path: string, method = "GET", body?: object, signal?: AbortSignal): Promise<unknown> {
  // 读请求超时后允许下一轮轮询。写请求可能已在服务器执行，不自动重发。
  const live = path.startsWith("calls/live?") || path === "extensions/online" || path === "trunks/options";
  const timeout = method === "GET" ? AbortSignal.timeout(live ? 8000 : 30000) : undefined;
  const readSignal = timeout && signal ? AbortSignal.any([signal, timeout]) : timeout ?? signal;
  let response: Response;
  let info;
  try {
    response = await fetch("/api/" + path, {
      method, signal: readSignal, cache: "no-store",
      headers: { "Content-Type": "application/json", "X-OpenVOS": "1" },
      body: body && JSON.stringify(body),
    });
    if (response.status === 401 && path === "auth/session") return null;
    if (response.status === 200 || response.status === 202) return await response.json();
    if (!response.ok) info = await response.json().catch(() => null);
  } catch (err) {
    if (signal?.aborted) throw err;
    if (timeout?.aborted) throw new Error("读取超时，请稍后重试");
    if (err instanceof SyntaxError) throw new Error("管理接口返回异常，请检查服务状态");
    throw new Error(method === "GET" ? "无法连接管理服务，请检查网络后重试" : "连接中断，操作结果未知，请先核对记录");
  }
  if (!response.ok) {
    if (response.status === 401 && path !== "auth/login") {
      window.dispatchEvent(new Event("session-expired"));
    }
    if (info?.retryAfter) {
      const until = new Date(Date.now() + info.retryAfter * 1000).toLocaleString("zh-CN");
      throw new Error(info.error + "。预计解封时间 " + until);
    }
    throw new Error(info?.error || "管理接口不可用，请检查服务和登录状态");
  }
}
