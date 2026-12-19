import { cp } from "node:fs/promises";

// 发布构建在干净工作区执行，保留 Next.js 的 _next 目录。
await cp("out", "../backend/internal/webui/dist", { recursive: true });
