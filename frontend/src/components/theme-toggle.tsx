import { Moon, Sun } from "lucide-react";
import { useState } from "react";
import { themeKey } from "../lib/theme";

export function ThemeToggle() {
  const [dark, setDark] = useState(() => typeof document !== "undefined" && document.documentElement.dataset.theme === "dark");
  function toggle() {
    const next = dark ? "light" : "dark";
    document.documentElement.dataset.theme = next;
    setDark(!dark);
    try { localStorage.setItem(themeKey, next); } catch { /* 禁用存储时仅在当前页面生效。 */ }
  }
  return <button className="theme-toggle" type="button" aria-label="深色模式" aria-pressed={dark}
    title={dark ? "切换到浅色模式" : "切换到深色模式"} onClick={toggle}>
    {dark ? <Sun size={18} aria-hidden /> : <Moon size={18} aria-hidden />}
  </button>;
}
