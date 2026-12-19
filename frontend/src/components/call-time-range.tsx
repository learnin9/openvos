import { CalendarDays } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";

type TimeRange = { startTime: string; endTime: string };
export type CallPeriod = TimeRange | { month: string } | null;

function todayInBeijing() {
  const day = new Date(Date.now() + 8 * 60 * 60 * 1000);
  day.setUTCHours(0, 0, 0, 0);
  return day;
}

function dateOnly(value: Date) {
  return value.toISOString().slice(0, 10);
}

function fullDays(first: string, last: string): TimeRange {
  return { startTime: first + "T00:00:00", endTime: last + "T23:59:59" };
}

function fullMonth(month: string): TimeRange {
  const last = new Date(month + "-01T00:00:00Z");
  last.setUTCMonth(last.getUTCMonth() + 1, 0);
  return fullDays(month + "-01", dateOnly(last));
}

function exactSeconds(value: string) {
  return value.length === 16 ? value + ":00" : value;
}

function displayTime(value: string, joiner: string) {
  return value.replaceAll("-", joiner).replace("T", " ");
}

function rangeError(draft: TimeRange, currentMonth: string) {
  if (!draft.startTime || !draft.endTime) return "请选择起始时间和结束时间";
  const month = draft.startTime.slice(0, 7);
  if (month !== draft.endTime.slice(0, 7)) return "只能查询同一个月的记录";
  if (draft.startTime > draft.endTime) return "结束时间不能早于起始时间";
  return month > currentMonth ? "请选择有效的查询时间" : "";
}

export function CallTimeRange({ period, onApply }: { period: CallPeriod; onApply: (period: CallPeriod) => void }) {
  const today = todayInBeijing();
  const currentMonth = dateOnly(today).slice(0, 7);
  const todayRange = fullDays(dateOnly(today), dateOnly(today));
  const appliedMonth = period && "month" in period ? period.month : "";
  const appliedRange = period && "startTime" in period ? period : todayRange;
  const [draft, setDraft] = useState<TimeRange>(todayRange);
  const [draftMonth, setDraftMonth] = useState("");
  const [clamped, setClamped] = useState(false);
  const [preset, setPreset] = useState("");
  const [appliedPreset, setAppliedPreset] = useState("今天");
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useId();
  const hint = useId();
  const { startTime, endTime } = appliedRange;
  const sameDay = startTime.slice(0, 10) === endTime.slice(0, 10);
  const endLabel = sameDay ? endTime.slice(11) : displayTime(endTime, "-");
  const rangeLabel = appliedMonth || (period ? `${displayTime(startTime, "-")} 至 ${endLabel}` : "今天");
  const error = rangeError(draft, currentMonth);

  useEffect(() => {
    if (!open) return;
    function closeOutside(event: PointerEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false);
    }
    document.addEventListener("pointerdown", closeOutside);
    return () => document.removeEventListener("pointerdown", closeOutside);
  }, [open]);

  function toggle() {
    if (!open) {
      setDraft(appliedMonth ? fullMonth(appliedMonth) : appliedRange);
      setDraftMonth(appliedMonth);
      setPreset(appliedPreset);
      setClamped(false);
    }
    setOpen(!open);
  }

  function setRecent(label: string, days: number) {
    setPreset(label);
    const first = new Date(today);
    first.setUTCDate(first.getUTCDate() - days + 1);
    const firstInMonth = currentMonth + "-01";
    const date = dateOnly(first);
    setDraft(fullDays(date < firstInMonth ? firstInMonth : date, dateOnly(today)));
    setDraftMonth("");
    setClamped(date < firstInMonth);
  }

  function setMonth(month: string) {
    setPreset(month === currentMonth ? "本月" : "");
    setDraftMonth(month);
    if (/^[1-9]\d{3}-\d{2}$/.test(month)) setDraft(fullMonth(month));
    setClamped(false);
  }

  function close() {
    setOpen(false);
    trigger.current?.focus();
  }

  return <div className="call-time-range" ref={root} onKeyDown={event => {
    if (!open || event.key !== "Escape") return;
    event.stopPropagation();
    close();
  }}>
    <button type="button" className="call-time-trigger" ref={trigger} onClick={toggle}
      aria-label="查询时间范围" aria-description={`${rangeLabel}（北京时间）`} aria-expanded={open} aria-controls={open ? panel : undefined}>
      <CalendarDays size={16} aria-hidden="true" /><strong>{rangeLabel}</strong>
    </button>
    {open && <form id={panel} className="call-time-panel" aria-label="选择查询时间" onSubmit={event => {
      event.preventDefault();
      if (error) return;
      setAppliedPreset(preset);
      if (draftMonth) onApply({ month: draftMonth });
      else onApply(draft.startTime === todayRange.startTime && draft.endTime === todayRange.endTime ? null : draft);
      close();
    }}>
      <div className="call-time-fields">
        {([{ key: "startTime", label: "起始时间" }, { key: "endTime", label: "结束时间" }] as const).map(field =>
          <label className="call-time-field" key={field.key}>
            <small>{field.label}</small>
            <input type="datetime-local" step="1" lang="zh-CN" value={draft[field.key]} min="1000-01-01T00:00:00"
              aria-invalid={!!error} aria-describedby={error || clamped ? hint : undefined} onChange={event => {
                setDraft({ ...draft, [field.key]: exactSeconds(event.target.value) });
                setDraftMonth("");
                setPreset("");
                setClamped(false);
              }} />
            <span className="call-time-value" aria-hidden="true">{draft[field.key] ? displayTime(draft[field.key], "/") : "年/月/日 时:分:秒"}</span>
          </label>)}
      </div>
      <div className="call-time-presets">
        {Object.entries({ "今天": 1, "近 7 天": 7, "本周": (today.getUTCDay() + 6) % 7 + 1, "近 30 天": 30 }).map(([label, days]) =>
          <button type="button" key={label} aria-pressed={preset === label} onClick={() => setRecent(label, days)}>{label}</button>)}
        <button type="button" aria-pressed={preset === "本月"} onClick={() => setMonth(currentMonth)}>本月</button>
      </div>
      {error && <p id={hint} role="alert">{error}</p>}
      {!error && clamped && <p id={hint}>快捷范围从本月 1 日起算。</p>}
      <div className="call-time-actions">
        <label>整月查询 <input aria-label="查询月份" type="month" value={draftMonth} min="1000-01" max={currentMonth}
          onChange={event => setMonth(event.target.value)} /></label>
        <button type="submit" className="button button--primary" disabled={!!error}>确认</button>
      </div>
    </form>}
  </div>;
}
