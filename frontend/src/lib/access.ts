export type Account = {
  id: string; code: string; name: string; billingMode: "prepaid" | "postpaid"; enabled: boolean;
};
export type Extension = {
  id: string; accountId: string; username: string; domain: string; online: boolean; enabled: boolean;
};
export type Trunk = {
  id: string; code: string; accountId: string | null; kind: "carrier" | "customer";
  sourceIp: string; sourcePort: number; sourceProto: string;
  gatewayIp: string; gatewayPort: number; gatewayProto: string;
  allowReceive: boolean; allowSend: boolean;
};
export type TrunkOptionsStatus = Record<string, { inbound?: "ok"; outbound?: "ok" | "failed" }>;
type Rule = { id: string; accountId: string; enabled: boolean };
export type Inbound = Rule & {
  sourceTrunkId: string; did: string; extensionId: string | null; targetTrunkId: string | null;
};
export type Outbound = Rule & { prefix: string; priority: number; targetTrunkId: string };
export type Access = {
  accounts: Account[]; extensions: Extension[]; trunks: Trunk[]; inbound: Inbound[]; outbound: Outbound[];
};
export const initial: Access = { accounts: [], extensions: [], trunks: [], inbound: [], outbound: [] };
export type Section = keyof Access;
export const titles = { accounts: "账户", extensions: "话机", trunks: "中继", inbound: "呼入路由", outbound: "呼出路由" };
export type Match = { code: string; prefix: string; priority: number };
export type Session = { username: string; mustChange: boolean };
export type Captcha = { id: string; image: string };

export function request(path: "auth/session"): Promise<Session>;
export function request(path: "auth/captcha"): Promise<Captcha>;
export function request(path: "auth/login" | "auth/password", method: "POST", body: object): Promise<Session>;
export function request(path: "access", method?: "GET"): Promise<Access>;
export function request(path: "extensions/online", method: "GET", body: undefined, signal: AbortSignal): Promise<string[]>;
export function request(path: "trunks/options", method: "GET", body: undefined, signal: AbortSignal): Promise<TrunkOptionsStatus>;
export function request(path: "preview", method: "POST", body: object): Promise<Match>;
export function request(path: string, method: "POST" | "PATCH" | "PUT", body: object): Promise<void>;
export async function request(path: string, method = "GET", body?: object, signal?: AbortSignal): Promise<unknown> {
  const response = await fetch("/api/" + path, {
    method, signal, cache: "no-store",
    headers: { "Content-Type": "application/json", "X-OpenVOS": "1" },
    body: body && JSON.stringify(body),
  });
  if (!response.ok) {
    const info = await response.json().catch(() => null);
    if (response.status === 401 && path !== "auth/login" && path !== "auth/session") {
      window.dispatchEvent(new Event("session-expired"));
    }
    if (info?.retryAfter) {
      const until = new Date(Date.now() + info.retryAfter * 1000).toLocaleString("zh-CN");
      throw new Error(info.error + "。预计解封时间 " + until);
    }
    throw new Error(info?.error || "管理接口不可用，请检查服务和登录状态");
  }
  return response.status === 200 ? response.json() : undefined;
}
