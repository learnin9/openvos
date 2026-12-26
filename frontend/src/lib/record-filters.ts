import type { Access, Section, TrunkOptionsStatus } from "./access";

export type AmountComparison = "gt" | "lt";

export function amountInMicros(value: string): bigint | null {
  const match = /^(-?)(\d*)(?:\.(\d{0,6}))?$/.exec(value.trim());
  if (!match) return null;
  const [, sign, whole, fraction = ""] = match;
  if (!whole && !fraction) return null;
  return BigInt(sign + (whole || "0") + fraction.padEnd(6, "0"));
}

export function matchesAmount(value: string, comparison: AmountComparison, threshold: bigint | null) {
  if (threshold === null) return true;
  const amount = amountInMicros(value);
  if (amount === null) return false;
  return comparison === "gt" ? amount > threshold : amount < threshold;
}

export function normalizeIP(value: string): string | null {
  const input = value.trim();
  if (/^(?:\d{1,3}\.){3}\d{1,3}$/.test(input)) {
    const octets = input.split(".").map(Number);
    return octets.every(octet => octet <= 255) ? octets.join(".") : null;
  }

  const ipv6 = input.startsWith("[") && input.endsWith("]") ? input.slice(1, -1) : input;
  if (!ipv6.includes(":") || !/^[\da-f:.]+$/i.test(ipv6)) return null;
  try {
    const canonical = new URL(`http://[${ipv6}]/`).hostname.slice(1, -1);
    // 中继接口将 IPv4 映射地址返回为 IPv4。
    const mapped = /^::ffff:([\da-f]{1,4}):([\da-f]{1,4})$/.exec(canonical);
    if (!mapped) return canonical;
    const high = parseInt(mapped[1], 16), low = parseInt(mapped[2], 16);
    return [high >> 8, high & 255, low >> 8, low & 255].join(".");
  } catch {
    return null;
  }
}

export type RecordDefaults = { accountId?: string; customerId?: string; extensionId?: string };

// 运营总览联查只限制明细。未取得注册状态时保留范围，避免把未知显示为零条。
export function overviewRecords(data: Access, section: Section, view: string | null,
  options?: TrunkOptionsStatus | null, statusFailed = false): { label: string; data?: Access } | undefined {
  if (section === "extensions" && view === "registered") {
    const label = "已注册分机";
    if (statusFailed) return { label };
    return { label, data: { ...data, extensions: data.extensions.filter(e => e.online) } };
  }
  if (section !== "trunks") return;
  if (view === "registered") {
    const label = "已注册中继";
    if (!options || statusFailed) return { label };
    const trunks = data.trunks.filter(t => t.accessMode === "dynamic" &&
      (t.allowSend || t.allowReceive) && options[t.id]?.registration);
    return { label, data: { ...data, trunks } };
  }
  if (view === "customer" || view === "carrier") {
    return { label: view === "customer" ? "下级客户中继" : "运营商中继",
      data: { ...data, trunks: data.trunks.filter(t => t.kind === view) } };
  }
}

// 列表和计数使用同一关联范围。编辑器始终拿全量数据，避免遗漏跨账户冲突。
export function relatedRecords(data: Access, section: Section, relation: string | null): {
  data: Access; label?: string; defaults?: RecordDefaults;
} {
  const match = relation?.match(/^(accounts|extensions|trunks)\/([1-9]\d*)$/);
  if (!match) return { data };
  const [, from, id] = match;
  const account = from === "accounts" && data.accounts.find(a => a.id === id);
  const trunk = from === "trunks" && data.trunks.find(t => t.id === id);
  const phone = from === "extensions" && data.extensions.find(e => e.id === id);
  const label = from === "accounts" ? "账户 " + (account ? account.code : "#" + id) :
    from === "trunks" ? "中继 " + (trunk ? trunk.code : "#" + id) :
    "话机 " + (phone ? phone.username + "@" + phone.domain : "#" + id);
  const defaults = account && !account.closed ? { accountId: id } : undefined;
  if (section === "extensions" && from === "accounts") {
    return { label, defaults, data: { ...data, extensions: data.extensions.filter(e => e.accountId === id) } };
  }
  if (section === "trunks" && from === "accounts") {
    return { label, defaults, data: { ...data, trunks: data.trunks.filter(t => t.accountId === id) } };
  }
  if (section === "inbound") {
    const inbound = data.inbound.filter(r => from === "accounts" ? r.accountId === id :
      from === "extensions" ? r.extensionId === id : r.sourceTrunkId === id || r.targetTrunkId === id);
    return { label, defaults, data: { ...data, inbound } };
  }
  if (section === "outbound" && from !== "extensions") {
    const outbound = data.outbound.filter(r => from === "accounts" ? r.accountId === id : r.targetTrunkId === id);
    return { label, defaults, data: { ...data, outbound } };
  }
  if (section === "mappings") {
    const phones = new Set(data.extensions.filter(e => e.accountId === id).map(e => e.id));
    const trunks = new Set(data.trunks.filter(t => t.accountId === id).map(t => t.id));
    const mappings = data.mappings.filter(m => from === "accounts"
      ? m.accountId === id || phones.has(m.extensionId) || trunks.has(m.customerId)
      : from === "extensions" ? m.extensionId === id : m.customerId === id);
    return { label, data: { ...data, mappings },
      defaults: phone ? { extensionId: id } : trunk && trunk.kind === "customer" ? { customerId: id } : undefined };
  }
  return { data };
}
