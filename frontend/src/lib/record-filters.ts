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
