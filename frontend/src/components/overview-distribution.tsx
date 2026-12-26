import { ArrowUpRight } from "lucide-react";
import { useState } from "react";
import { customerSlices, failureSlices, treeColumns, type DashboardData, type Slice } from "../lib/dashboard";
import { failureName, micros, percent, type ReportRow } from "../lib/reports";
import { count, yuan, type OverviewTotals } from "./overview-data";

const palette = ["#255779","#11695f","#4b567b","#516477","#28687b","#586a85"];
const colors = ["var(--sky)", "var(--violet)", "var(--orange)", "var(--mint)"];

function Title({ title, href }: { title: string; href: string }) {
  return <h2><a className="heading" href={href} aria-label={"查看" + title + "报表"}>
    {title}<ArrowUpRight size={18}/></a></h2>;
}

function share(n: number, total: number) {
  if (n > 0 && n * 10000 < total) return "<0.01%";
  return percent(n,total).replace(/\.00%$/, "%");
}

type Props = { data?: DashboardData; totals?: OverviewTotals; empty: string };

export function CustomerTree({ data, totals, empty }: Props) {
  const total = totals?.traffic.calls ?? 0;
  const items = data && total ? customerSlices(data.customers, total) : [];
  const columns = treeColumns(items,total);
  function tile(item: Slice) {
    const label = item.name + (item.code && item.code !== item.name ? " · " + item.code : "") + " · " + count(item.count) + " 通";
    return <a className="tree-cell" key={item.code == null ? "other" : "account-" + item.code} title={item.code ? label + " · 查看呼出分布" : label}
      aria-label={label + "，占比 " + share(item.count,total) + (item.code ? "，查看呼出分布" : "，查看客户报表")}
      href={item.code ? "#carrierReport?" + new URLSearchParams({ customer: item.code }) : "#customerReport"}
      style={{ flexGrow:columns.length ? item.count : 1, background:palette[items.indexOf(item)] }}>
      <span>{item.name}</span><b>{share(item.count,total)}</b>
    </a>;
  }
  return <section className="ov-card lower">
    <Title title="客户话务分布" href="#customerReport"/>
    {!items.length ? <div className="ov-empty">{totals ? "今日暂无客户话务" : empty}</div> :
      columns.length ? <div className="tree">{columns.map(({ rows,weight },i) =>
        <div className="treecol" key={i} style={{ flexGrow:weight }}>{rows.map(tile)}</div>)}</div> :
        <div className="tree-list">{items.map(tile)}</div>}
  </section>;
}

export function FailureRing({ data, totals, empty, drill }: Props & { drill: (row: ReportRow) => void }) {
  const [focus, setFocus] = useState<number>();
  const items = data && totals ? failureSlices(data.failures, failureName) : [];
  const total = items.reduce((n,item) => n+item.count,0);
  const active = focus == null ? undefined : items[focus];
  return <section className="ov-card lower">
    <Title title="失败与取消原因" href="#failures"/>
    {!items.length ? <div className="ov-empty">{totals ? "今日暂无失败或取消" : empty}</div> :
      <div className="donutwrap">
        <div className="donut"><svg viewBox="0 0 180 180" aria-hidden="true">
          {items.map(({count:n},i) => {
            const offset = items.slice(0,i).reduce((a,item) => a+item.count,0)/total*360;
            const arc = n/total*100;
            const gap = items.length === 1 ? 0 : Math.min(.85,arc*.15);
            return <circle key={i} cx="90" cy="90" r="74" pathLength="100" strokeWidth={focus === i ? 29 : 22}
              fill="none" stroke={colors[i]} strokeDasharray={`${arc-gap} 100`} transform={`rotate(${offset-90} 90 90)`}/>;
          })}
        </svg><div className="center"><strong>{count(active?.count ?? total)}</strong><small>{active?.name ?? "失败及取消"}</small></div></div>
        <div className="reasons">{items.map(({name,count:n,row},i) => {
          const label = (row && row.key !== "0" ? "SIP "+row.key+" · " : "")+name+" · "+count(n)+" 通 · "+share(n,total);
          const props = {title:label,"aria-label":label,className:"reason",onMouseEnter:()=>setFocus(i),onMouseLeave:()=>setFocus(undefined),
            onFocus:()=>setFocus(i),onBlur:()=>setFocus(undefined)};
          const content = <><i className="dot" style={{background:colors[i]}}/><span>{name === "其他失败" && row && row.key !== "0" ? "SIP "+row.key : name}</span><b>{share(n,total)}</b></>;
          return row ? <button key={i} {...props} aria-haspopup="dialog" onClick={() => drill(row)}>{content}</button> :
            <a key={i} {...props} href="#failures">{content}</a>;
        })}</div>
      </div>}
  </section>;
}

export function FinanceCard({ totals, empty }: Omit<Props, "data">) {
  const f = totals?.finance;
  const loss = f && micros(f.profit)<0n;
  const sale = f && yuan(f.sale);
  return <section className="ov-card lower finance">
    <Title title="呼出收支" href="#finance"/>
    {!f ? <div className="ov-empty">{empty}</div> : <>
      <div className="spread"><small>客户应收</small>
        <b className="income" style={sale && sale.length > 16 ? { fontSize: "16px" } : undefined}>{sale}</b></div>
      {loss ? <small className="negative loss">核算成本超出应收 {yuan(f.profit.slice(1))}</small> :
        <div className="amount-bar" aria-hidden="true">
          {micros(f.cost) > 0n && <i style={{flexGrow:Number(micros(f.cost))}}/>}
          {micros(f.profit) > 0n && <i style={{flexGrow:Number(micros(f.profit)), background:"var(--mint)"}}/>}
        </div>}
      <dl>
        <div className="spread"><dt><i className="dot" style={{background:"var(--sky)"}}/>核算成本</dt><dd>{yuan(f.cost)}</dd></div>
        <div className="spread"><dt><i className="dot" style={loss ? {background:"var(--red)"} : undefined}/>核算毛利</dt>
          <dd className={loss ? "negative" : "ok"}>{yuan(f.profit)}</dd></div>
      </dl>
      <div className="debit"><span>客户实扣 {yuan(f.customerDebit)}</span><span>上家实扣 {yuan(f.carrierDebit)}</span></div>
    </>}
  </section>;
}
