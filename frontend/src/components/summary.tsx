import { SlidersHorizontal } from "lucide-react";
import { useState } from "react";
import { Access, AccessSection } from "../lib/access";
import type { EditItem } from "./editor";
import type { RecordDefaults } from "../lib/record-filters";

export function MappingSummary({ data, disabled, edit, defaults }: {
  data: Access; disabled: boolean; edit: (item: EditItem) => void; defaults?: RecordDefaults;
}) {
  const [device, setDevice] = useState(defaults?.customerId ? "t" + defaults.customerId : defaults?.extensionId ? "e" + defaults.extensionId : "");
  const trunk = data.trunks.find(t => "t" + t.id === device);
  const phone = data.extensions.find(e => "e" + e.id === device);
  const accounts = new Map(data.accounts.map(a => [a.id, a.code]));
  const customers = data.trunks.filter(t => t.kind === "customer");
  const carriers = data.trunks.filter(t => t.kind === "carrier");
  const review = data.mappings.filter(m => m.needsReview).length;
  return <section className="mapping-summary records" aria-label="号码配置概况">
    <div><h2>号码映射</h2>
      <p>启用 {data.mappings.filter(m => m.enabled).length} / {data.mappings.length} 条
        {review > 0 && <span> · {review} 条待核对</span>}</p></div>
    <div className="device-picker">
      <label htmlFor="plan-device"><SlidersHorizontal size={16} aria-hidden />设备拨号规则</label>
      <select id="plan-device" disabled={disabled} value={trunk || phone ? device : ""} onChange={e => setDevice(e.target.value)}>
        <option value="">{data.trunks.length || data.extensions.length ? "选择中继或话机" : "请先创建中继或话机"}</option>
        <optgroup label="客户中继">{customers.map(t =>
          <option key={t.id} value={"t" + t.id}>{t.code} · 主叫映射{t.plan?.mapCaller ? "已开" : "未开"}</option>)}</optgroup>
        <optgroup label="运营商中继">{carriers.map(t =>
          <option key={t.id} value={"t" + t.id}>{t.code} · 被叫映射{t.plan?.mapCalled ? "已开" : "未开"}</option>)}</optgroup>
        <optgroup label="平台话机">{data.extensions.map(e =>
          <option key={e.id} value={"e" + e.id}>{e.username}@{e.domain} · {accounts.get(e.accountId)}</option>)}</optgroup>
      </select>
      <button type="button" className="row-edit" disabled={disabled || (!phone && !trunk)} onClick={() => {
        if (trunk) edit({ mode: "trunks", trunk, openPlan: true });
        if (phone) edit({ mode: "extensions", extension: phone, openPlan: true });
      }}>配置规则</button>
    </div>
  </section>;
}

export function Summary({ data, section, offline }: { data: Access; section: AccessSection; offline: boolean }) {
  if (section === "trunks") {
    const carriers = data.trunks.filter(t => t.kind === "carrier").length;
    return <span>客户 {data.trunks.length - carriers} · 运营商 {carriers}</span>;
  }
  if (section === "extensions") {
    return <span>{offline ? "注册状态暂不可用" : "在线 " + data.extensions.filter(e => e.online).length + " / " + data.extensions.length}</span>;
  }
  if (section === "mappings" || section === "rates") return null;
  const rows = data[section];
  return <span>已启用 {rows.filter(row => row.enabled).length} / {rows.length}</span>;
}
