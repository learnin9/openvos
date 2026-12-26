import "./globals.css";
import "./forms.css";
import "./login.css";
import "@xterm/xterm/css/xterm.css";
import "./signal-console.css";
import "./reports.css";
import "./dashboard.css";
import { initialThemeScript } from "../lib/theme";

export const metadata = {
  title: "OpenVOS 系统 · 运营总览",
  icons: { icon: { url: "/favicon.ico?v=24a5f27b", type: "image/x-icon" } },
};

export default function Layout({ children }: { children: React.ReactNode }) {
  return <html lang="zh-CN" suppressHydrationWarning>
    <head><script dangerouslySetInnerHTML={{ __html: initialThemeScript }} /></head>
    <body>{children}</body>
  </html>;
}
