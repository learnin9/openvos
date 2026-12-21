import "./globals.css";
import "./forms.css";
import "./login.css";
import "@xterm/xterm/css/xterm.css";
import "./signal-console.css";
import "./reports.css";

export const metadata = {
  title: "OpenVOS 系统 · 接入管理",
  icons: { icon: { url: "/favicon.ico?v=24a5f27b", type: "image/x-icon" } },
};

export default function Layout({ children }: { children: React.ReactNode }) {
  return <html lang="zh-CN"><body>{children}</body></html>;
}
