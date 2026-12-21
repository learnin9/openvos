import { memo, useEffect, useRef, useState } from "react";
import { count, yuan, type OverviewTotals } from "./overview-data";

const tabs = ["话务量", "应答率", "收支"] as const;
const paints = ["var(--sky)", "var(--mint)"];
type Point = { x: number; y: number };

// 相邻采样点之间保持单调，缺失的应答率断开显示。
function line(points: Point[]) {
  return points.map(({ x, y }, i) => {
    if (!i) return `M${x},${y}`;
    const prev = points[i-1], t = (x-prev.x)*0.4;
    return `C${prev.x+t},${prev.y} ${x-t},${y} ${x},${y}`;
  }).join(" ");
}

function Gradient({ id, color }: { id: string; color: string }) {
  return <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
    <stop stopColor={color} stopOpacity=".24" /><stop offset="1" stopColor={color} stopOpacity=".01" />
  </linearGradient>;
}

export const Wave = memo(function Wave() {
  return <svg className="wave" viewBox="0 0 320 150" preserveAspectRatio="none" aria-hidden="true">
    <defs><linearGradient id="voice-wave"><stop stopColor="#26c8f5" stopOpacity="0"/>
      <stop offset=".55" stopColor="#39efd5"/><stop offset="1" stopColor="#75a2ff"/></linearGradient></defs>
    {Array.from({ length: 42 }, (_,i) => <path key={i} fill="none" stroke="url(#voice-wave)" strokeWidth=".86" opacity=".64"
      d={`M95 90 C165 ${150-i*3} 183 ${35+i*3} 227 ${68+i} S280 ${4-i*.6} 330 ${52+i*1.8}`} />)}
  </svg>;
});

function segments(data: number[], x: (i: number) => number, y: (v: number) => number) {
  const result: Point[][] = [];
  data.forEach((v,i) => {
    if (!Number.isFinite(v)) return;
    if (!Number.isFinite(data[i-1])) result.push([]);
    result[result.length-1].push({ x: x(i), y: y(v) });
  });
  return result;
}

export function Spark({ totals, field }: { totals?: OverviewTotals; field: "calls" | "rate" | "profit" }) {
  if (!totals || !(field === "profit" ? totals.finance.calls : totals.traffic.calls)) return null;
  const values = totals.hours.slice(-12).map(item => parseFloat(String(item[field])));
  const finite = values.filter(Number.isFinite);
  if (finite.length < 2) return null;
  const min = Math.min(...finite), max = Math.max(...finite);
  const paths = segments(values, i => i * 100 / (values.length-1), v => min === max ? 18 : 32 - 29*(v-min)/(max-min));
  const id = "mini-" + field;
  return <svg viewBox="0 0 100 40" className="spark" aria-hidden="true">
    <defs><Gradient color="currentColor" id={id}/></defs>
    {paths.map((points,i) => <g key={i}>
      <path d={line(points) + ` V40 H${points[0].x}Z`} fill={`url(#${id})`} />
      <path d={line(points)} fill="none" stroke="currentColor" strokeWidth="2.1" />
    </g>)}
  </svg>;
}

export function OverviewTrend({ totals, empty }: { totals?: OverviewTotals; empty: string }) {
  const [tab, setTab] = useState<typeof tabs[number]>("话务量");
  const [hover, setHover] = useState<number>();
  const ref = useRef<HTMLDivElement>(null);
  const [box, setBox] = useState({ width: 600, height: 210 });
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) => setBox(entry.contentRect));
    observer.observe(ref.current!);
    return () => observer.disconnect();
  }, []);
  const rate = tab === "应答率", funds = tab === "收支";
  const rows = totals?.hours ?? [];
  const series = !totals ? [] : rate ? [{ name: "应答率", total: totals.asr,
    values: rows.map(r => parseFloat(r.rate)), labels: rows.map(r => r.rate) }] : funds ? [
    { name: "客户应收", total: yuan(totals.finance.sale), values: rows.map(r => Number(r.sale)), labels: rows.map(r => yuan(r.sale)) },
    { name: "核算成本", total: yuan(totals.finance.cost), values: rows.map(r => Number(r.cost)), labels: rows.map(r => yuan(r.cost)) },
  ] : [
    { name: "呼叫量", total: count(totals.traffic.calls), values: rows.map(r => r.calls), labels: rows.map(r => count(r.calls)) },
    { name: "应答量", total: count(totals.traffic.answered), values: rows.map(r => r.answers), labels: rows.map(r => count(r.answers)) },
  ];
  // 浮点数仅用于图形坐标，提示框和合计始终使用原始精度。
  const max = Math.max(...series.flatMap(s => s.values).filter(Number.isFinite), funds ? 0.000001 : 4);
  const unit = 10 ** Math.floor(Math.log10(max/4));
  const top = rate ? 100 : Math.ceil(max / (4*unit))*4*unit;
  const compact = (v: number) => v >= 1e12 ? count(v/1e12)+"万亿" : v >= 1e8 ? count(v/1e8)+"亿" :
    v >= 10000 ? count(v/10000)+"万" : v > 0 && v < .01 ? Number(v.toPrecision(2)).toString() : count(v);
  const width = Math.max(1, box.width - 84), height = Math.max(1, box.height - 36);
  const x = (i: number) => 60 + width * (rows.length > 1 ? i/(rows.length-1) : .5);
  const y = (v: number) => 7+height*(1-v/top);
  const step = Math.max(1, Math.ceil((rows.length-1)*56/width));
  const active = Math.min(hover ?? (rows.length-1), rows.length-1);
  const legend = (i: number) => series.map(s => s.name + " " + s.labels[i]).join("，");
  return <section className="ov-card trend">
    <div className="heading"><h2>{rate ? "今日应答率" : funds ? "今日呼出收支" : "今日话务趋势"}</h2>
      <div className="seg" aria-label="趋势指标" role="group">{tabs.map(t =>
        <button key={t} aria-pressed={t === tab} onClick={() => { setTab(t); setHover(undefined); }}>{t}</button>)}</div>
    </div>
    <div className="legend">{series.map((s,i) =>
      <span key={s.name}><i className="dot" style={{ background: paints[i] }}/>{s.name}<b>{s.total}</b></span>)}</div>
    <div className="chart" ref={ref}>
      {!totals || !(funds ? totals.finance.calls : totals.traffic.calls) ? <div className="ov-empty">{totals ? (funds ? "今日暂无呼出" : "今日暂无话单") : empty}</div> :
        <div className="plot">
          <svg aria-hidden="true">
            {[4,3,2,1,0].map(k => <g key={k}>
              <path d={`M60 ${y(k*top/4)}h${width}`} stroke="var(--grid)" strokeDasharray="4 4" />
              <text x="52" y={y(k*top/4)+4} textAnchor="end">{compact(k*top/4)}{rate && "%"}</text>
            </g>)}
            {rows.map(({ time },i) => (i === rows.length-1 || (i%step === 0 && i < rows.length-1-step*.65)) &&
              <text x={x(i)} key={time} y={height+32} textAnchor="middle">{time}</text>)}
            {series.map(({name, values},j) => <g key={name}>
              <defs><Gradient id={"overview-curve-"+j} color={paints[j]}/></defs>
              {segments(values,x,y).map((points,i) => points.length === 1 ?
                <circle key={i} cx={points[0].x} cy={points[0].y} r="4" fill={paints[j]}/> :
                <g key={i}><path d={line(points)+` V${height+7} H${points[0].x}Z`} fill={`url(#overview-curve-${j})`}/>
                  <path d={line(points)} stroke={paints[j]} strokeWidth="2.8" strokeLinecap="round" fill="none"/></g>)}
            </g>)}
            {hover != null && <g>
              <path d={`M${x(active)} 7v${height}`} stroke="var(--dim)" strokeDasharray="4 4"/>
              {series.map((s,i) => Number.isFinite(s.values[active]) && <circle key={s.name} cx={x(active)}
                cy={y(s.values[active])} r="5" fill={paints[i]} stroke="var(--card)" strokeWidth="2"/>)}
            </g>}
          </svg>
          <input type="range" aria-label="查看小时数据" min={0} max={rows.length-1} value={active}
            aria-valuetext={rows[active].time + " " + legend(active)}
            onChange={e => setHover(Number(e.target.value))} onFocus={() => setHover(active)}
            onPointerMove={e => setHover(Math.round(Math.max(0,Math.min(1,(e.clientX-e.currentTarget.getBoundingClientRect().left)/width))*(rows.length-1)))}
            onPointerLeave={e => { if (e.pointerType === "mouse") setHover(undefined); }}
            onBlur={() => setHover(undefined)} onKeyDown={e => { if (e.key === "Escape") setHover(undefined); }} />
          {hover != null && <div className="ov-tip" style={x(active) < box.width/2 ? {left:x(active)+8} : {right:box.width-x(active)+8}}>
            {rows[active].time} – {rows[active].until}
            {series.map((s,i) => <div key={s.name}><i className="dot" style={{ background: paints[i] }}/>{s.name}<b>{s.labels[active]}</b></div>)}
          </div>}
        </div>}
    </div>
  </section>;
}
