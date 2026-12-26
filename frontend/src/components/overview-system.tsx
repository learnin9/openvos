import { Activity, Clock3, Cpu, HardDrive, MemoryStick, Monitor, Network, TriangleAlert } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { request } from "../lib/access";
import type { DashboardSystem, SystemCapacity } from "../lib/dashboard";
import { count, useSnapshot } from "./overview-data";

const interval = 5;
const trendWindow = 60_000;
const readSystem = (signal: AbortSignal) => request("dashboard/system", "GET", undefined, signal);
const decimal = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
const days = new Intl.NumberFormat("zh-CN", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
const beijing = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", year: "numeric", month: "2-digit", day: "2-digit",
  hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23",
});
const clock = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23",
});

function size(value: number | null | undefined, base: number, units: readonly string[]) {
  if (value == null) return "—";
  let scaled = value, unit = 0;
  while (scaled >= base && unit < units.length - 1) {
    scaled /= base;
    unit++;
  }
  return decimal.format(scaled) + " " + units[unit];
}
const bytes = (value: number | null | undefined) => size(value, 1024, ["B", "KiB", "MiB", "GiB", "TiB", "PiB"]);
const bitRate = (value: number | null | undefined) => size(value, 1000, ["bit/s", "kbit/s", "Mbit/s", "Gbit/s", "Tbit/s"]);
const dateTime = (value: string) => <time dateTime={value}>{beijing.format(new Date(value))}</time>;

function Card({ title, icon: Icon, children, tools, wide }: {
  title: string; icon: typeof Cpu; children: ReactNode; tools?: ReactNode; wide?: boolean;
}) {
  return <section className={"ov-card sys-card" + (wide ? " sys-wide" : "")}>
    <div className="sys-card-heading"><h3 className="inline"><Icon size={17} aria-hidden />{title}</h3>{tools}</div>
    {children}
  </section>;
}

function Details({ rows }: { rows: [string, ReactNode][] }) {
  return <dl className="sys-details">{rows.map(([label, value]) =>
    <div key={label}><dt>{label}</dt><dd>{value ?? "—"}</dd></div>)}</dl>;
}

function Capacity({ data, label }: { data?: SystemCapacity | null; label: string }) {
  const percent = data && 100 * data.used / data.total;
  return <>
    <p className="sys-value">{bytes(data?.used)} <small>已用</small></p>
    <div className="sys-gauge">
      {percent != null ? <meter min={0} max={100} value={percent} aria-label={label} /> :
        <span className="sys-meter-placeholder" />}
      <span>{percent != null ? decimal.format(percent) + "%" : "—"}</span>
    </div>
    <Details rows={[["总容量", bytes(data?.total)], ["可用", bytes(data?.available)]]}/>
  </>;
}

type Series = { className: string; values: (number | null)[] };

function Trend({ history, series, max, format }: {
  history: DashboardSystem[]; series: Series[]; max: number; format: (n: number) => string;
}) {
  const times = history.map(sample => Date.parse(sample.observedAt));
  const start = (times.at(-1) ?? 0) - trendWindow;
  const path = (values: Series["values"]) => values.map((value, i) => {
    if (value == null) return "";
    const disconnected = i === 0 || values[i - 1] == null || times[i] - times[i - 1] > interval * 2500;
    return `${disconnected ? "M" : "L"} ${(times[i] - start) / trendWindow * 240} ${46 - 44 * value / max}`;
  }).join(" ");
  const ready = series.some(({ values }) => values.some((v, i) =>
    v != null && i > 0 && values[i - 1] != null && times[i] - times[i - 1] <= interval * 2500));
  return <div className="sys-trend" aria-hidden="true">
    {ready ? <>
      <svg viewBox="0 0 240 48" preserveAspectRatio="none">
        <path className="sys-baseline" d="M 0 2 H 240 M 0 24 H 240 M 0 46 H 240" />
        {series.map(({ className, values }) => <path key={className} className={className} d={path(values)} />)}
      </svg>
      <div className="sys-trend-scale"><span>最近 60 秒</span><span>0 – {format(max)}</span></div>
    </> : <small>{history.length && series.some(({values}) => values.some(v => v != null)) ? "正在积累趋势…" : "暂无趋势数据"}</small>}
  </div>;
}

function NetworkCard({ data, history }: { data?: DashboardSystem; history: DashboardSystem[] }) {
  const [selected, setSelected] = useState("");
  const network = data?.network;
  useEffect(() => {
    if (!network?.length || network.some(item => item.name === selected)) return;
    let busiest = "", peak = 0;
    for (const item of network) {
      const rate = (item.rxBitsPerSec ?? 0) + (item.txBitsPerSec ?? 0);
      if (rate > peak) {
        busiest = item.name;
        peak = rate;
      }
    }
    if (busiest) setSelected(busiest);
  }, [network, selected]);
  const active = network?.find(item => item.name === selected) ?? network?.[0];
  const rates = history.map(sample => sample.network?.find(item => item.name === active?.name));
  const rx = rates.map(item => item?.rxBitsPerSec ?? null);
  const tx = rates.map(item => item?.txBitsPerSec ?? null);
  const max = Math.max(1000, ...rx.map(v => v ?? 0), ...tx.map(v => v ?? 0));
  const unit = 10 ** Math.floor(Math.log10(max));
  return <Card title="网卡流量" icon={Network} wide tools={network?.length ?
    <select aria-label="监控网卡" value={active?.name} onChange={e => setSelected(e.target.value)}>
      {network.map(item => <option key={item.name}>{item.name}</option>)}
    </select> : undefined}>
    <div className="sys-rates">
      <div><small><i className="sys-line" />接收</small><b>{bitRate(active?.rxBitsPerSec)}</b></div>
      <div><small><i className="sys-line sys-send" />发送</small><b>{bitRate(active?.txBitsPerSec)}</b></div>
    </div>
    {network?.length === 0 ? <p className="sys-muted">未检测到非回环网卡</p> :
      <Trend history={history} series={[{ className: "sys-rx", values: rx }, { className: "sys-tx", values: tx }]}
        max={Math.ceil(max / unit) * unit} format={bitRate}/>}
  </Card>;
}

export function OverviewSystem() {
  const { data, error, retry, retrying } = useSnapshot(readSystem, interval);
  const [samples, setSamples] = useState<DashboardSystem[]>([]);
  useEffect(() => {
    if (!data) return;
    const at = Date.parse(data.observedAt);
    setSamples(previous => previous.at(-1)?.observedAt === data.observedAt ? previous :
      [...previous.filter(sample => {
        const time = Date.parse(sample.observedAt);
        return time < at && time >= at - trendWindow && sample.process.startedAt === data.process.startedAt;
      }), data]);
  }, [data]);
  const history = data ? samples : [];
  const system = data?.system, process = data?.process, go = data?.go;
  return <section className="ov-system" aria-labelledby="ov-system-title">
    <div className="sys-heading">
      <h2 id="ov-system-title">系统运行状态</h2>
      <small>{data ? <>采样于 <time dateTime={data.observedAt}>{clock.format(new Date(data.observedAt))}</time>（北京时间） · 每 {interval} 秒刷新</> :
        error ? "等待下一次采样" : "正在读取系统指标…"}</small>
    </div>
    {error && <div className="ov-warning" role="status"><TriangleAlert size={16} aria-hidden />系统指标读取失败，{error}
      <button type="button" onClick={retry} aria-disabled={retrying}>{retrying ? "正在重试…" : "重试"}</button>
    </div>}
    <div className="sys-grid">
      <Card title="操作系统" icon={Monitor}>
        <p className="sys-value sys-os">{system?.name ?? "—"}</p>
        <Details rows={[["主机名", system?.hostname || "—"], ["内核版本", system?.kernel || "—"], ["架构", system?.arch]]}/>
      </Card>
      <Card title="CPU 负载" icon={Cpu}>
        <p className="sys-value">{data?.cpuPercent == null ? "—" : decimal.format(data.cpuPercent) + "%"}</p>
        <p className="sys-muted">{system ? `${count(system.logicalCpus)} 个逻辑 CPU` : "—"}</p>
        {data?.load && <p className="sys-muted">平均负载 1 / 5 / 15 分钟<br/>{data.load.map(n => n.toFixed(2)).join(" / ")}</p>}
        <Trend history={history} max={100} format={n => n + "%"}
          series={[{ className: "sys-rx", values: history.map(sample => sample.cpuPercent) }]} />
      </Card>
      <Card title="物理内存" icon={MemoryStick}><Capacity data={data?.memory} label="物理内存使用率"/></Card>
      <Card title={`硬盘容量${data?.disk ? " · " + data.disk.path : ""}`} icon={HardDrive}>
        <Capacity data={data?.disk} label="系统盘使用率"/>
      </Card>
      <NetworkCard data={data} history={history}/>
      <Card title="OpenVOS 进程" icon={Clock3}>
        <p className="sys-value">{process ? (process.uptimeSeconds < 864 ?
          "< 0.01" : days.format(process.uptimeSeconds / 86400)) + " 天" : "—"}</p>
        <Details rows={[["启动时间", process && dateTime(process.startedAt)],
          ["编译时间", process?.builtAt ? dateTime(process.builtAt) : process ? "未写入" : "—"],
          ["常驻内存", bytes(process?.residentBytes)]]}/>
      </Card>
      <Card title="Go 运行时" icon={Activity}>
        <p className="sys-value">{bytes(go?.heapBytes)}</p>
        <p className="sys-muted">当前堆占用</p>
        <Details rows={[["堆目标", bytes(go?.heapGoal)], ["GC 次数", go && count(go.gcCycles)],
          ["Goroutine", go && count(go.goroutines)], ["Go 版本", go?.version]]}/>
      </Card>
    </div>
  </section>;
}
