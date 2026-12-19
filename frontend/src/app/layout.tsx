import "./globals.css";
import "./forms.css";
import "./login.css";

export const metadata = { title: "OpenVOS 系统 · 接入管理" };

export default function Layout({ children }: { children: React.ReactNode }) {
  return <html lang="zh-CN"><body>{children}</body></html>;
}
