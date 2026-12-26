import { useMemo, useState } from "react";
import { labels, metrics, type Metric, type ReportGroup, type ReportRow } from "../lib/reports";

const series: Record<string, Metric[]> = {
  "呼叫与应答": ["calls", "answered"],
  "应答率": ["asr"],
  "平均通话时长": ["acd"],
  "应收与成本": ["sale", "cost", "profit"],
};
const colors = ["var(--chart-blue)", "var(--accent)", "var(--chart-orange)"];

function timeline(rows: ReportRow[], group: ReportGroup, start: string, end: string, checkedAt: string) {
  const buckets = new Map(rows.map(row => [row.key, row]));
  const points = [];
  const time = new Date(start + "T00:00Z");
  if (group === "month") time.setUTCDate(1);
  // 检查截止时刻不含当前分钟，避免把尚未检查的时段画成零话务。
  const until = Math.min(Date.parse(end) + 86400000, Date.parse(checkedAt) + 8 * 3600000);
  while (time.getTime() < until) {
    const key = time.toISOString().slice(0, group === "month" ? 7 : group === "day" ? 10 : 16).replace("T", " ");
    const row = buckets.get(key);
    points.push({ key, values: row ? metrics(row, 0) : null });
    if (group === "month") time.setUTCMonth(time.getUTCMonth() + 1);
    else time.setUTCHours(time.getUTCHours() + (group === "hour" ? 1 : 24));
  }
  return points;
}

export function ReportTrend({ rows, group, start, end, checkedAt }: {
  rows: ReportRow[]; group: ReportGroup; start: string; end: string; checkedAt: string;
}) {
  const [tab, setTab] = useState("呼叫与应答");
  const [hover, setHover] = useState<number>();
  const points = useMemo(() => timeline(rows, group, start, end, checkedAt), [rows, group, start, end, checkedAt]);
  const lines = series[tab];
  const n = points.length;
  const index = Math.min(hover ?? n - 1, n - 1);
  const value = (i: number, field: Metric) => points[i].values?.[field] ??
    (field === "asr" || field === "acd" ? "—" : "0");
  const chart = useMemo(() => {
    // 仅绘图坐标转换为浮点数，悬停和导出始终使用精确字符串。
    const data = lines.map(field => points.map((point) => point.values ? parseFloat(point.values[field]) :
      field === "asr" || field === "acd" ? NaN : 0));
    const values = data.flat().filter(Number.isFinite);
    const min = Math.min(0, ...values);
    const max = lines[0] === "asr" ? 100 : Math.max(0, ...values) || (min === 0 ? 1 : 0);
    const y = (v: number) => 8 + (max - v) * 144 / (max - min);
    const x = (i: number) => n > 1 ? 1000 * i / (n - 1) : 500;
    const paths = data.map(row => row.map((v, i) => !Number.isFinite(v) ? "" :
      (Number.isFinite(row[i-1]) ? "L" : "M") + x(i) + "," + y(v) + "h0.1").join(""));
    return { data, min, max, x, y, paths };
  }, [lines, points, n]);
  if (!n) return null;
  const axis = (v: number) => v.toLocaleString("zh-CN", { maximumSignificantDigits: 4 }) + (lines[0] === "asr" ? "%" : "");
  const suffix = group === "hour" && start === end ? 11 : group === "month" ? 0 : 5;
  return <section className="records report-trend" aria-label="话务趋势">
    <header><h2>话务趋势</h2><div role="group" aria-label="趋势指标">{Object.keys(series).map(name =>
      <button key={name} aria-pressed={name === tab} onClick={() => setTab(name)}>{name}</button>)}</div></header>
    <div className="trend-values"><span>{points[index].key}</span>{lines.map((field, i) =>
      <span key={field}><i style={{ background: colors[i] }} />{labels[field]} <b>{value(index, field)}</b></span>)}</div>
    <div className="trend-plot">
      <div>{[chart.max, (chart.max + chart.min) / 2, chart.min].map(v => <span key={v}>{axis(v)}</span>)}</div>
      <div className="trend-graph">
        <svg viewBox="0 0 1000 160" preserveAspectRatio="none" aria-hidden="true">
          {[8, 80, 152].map(y => <path key={y} d={"M0 " + y + "h1000"} stroke="var(--line)" strokeDasharray="4 4"/>)}
          <path d={"M0 " + chart.y(0) + "h1000"} stroke="var(--line)" />
          {chart.paths.map((path, i) => <path key={i} d={path} fill="none" stroke={colors[i]}
            strokeWidth="2.5" vectorEffect="non-scaling-stroke" strokeLinecap="round" />)}
          <path d={"M" + chart.x(index) + " 0v160"} stroke="var(--field-border)" />
        </svg>
        {chart.data.map((row, i) => Number.isFinite(row[index]) && <i key={i} style={{
          background: colors[i], left: chart.x(index) / 10 + "%", top: chart.y(row[index]),
        }} />)}
        <input aria-label="查看趋势时段" type="range" min="0" max={n - 1} value={index}
          aria-valuetext={[points[index].key, ...lines.map(field => labels[field] + value(index, field))].join("，")}
          onChange={event => setHover(Number(event.target.value))}
          onPointerMove={event => {
            if (event.pointerType !== "mouse") return;
            const rect = event.currentTarget.getBoundingClientRect();
            setHover(Math.max(0, Math.round((event.clientX - rect.left) / rect.width * (n - 1))));
          }}/>
        <div className="trend-axis">{[...new Set([0, Math.floor((n - 1) / 2), n - 1])].map(i =>
          <span key={i}>{points[i].key.slice(suffix)}</span>)}</div>
      </div>
    </div>
  </section>;
}
