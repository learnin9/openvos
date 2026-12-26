import { cp, readdir, realpath, unlink } from "node:fs/promises";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const out = fileURLToPath(new URL("../out/", import.meta.url));
const dist = fileURLToPath(new URL("../../backend/internal/webui/dist/", import.meta.url));
const assets = "_next/static";
const current = new Set(await readdir(join(out, assets), { recursive: true }));
if (!current.size) throw new Error("前端静态资源为空，停止嵌入");
await cp(out, dist, { recursive: true });

// go:embed 会打包整个 dist。仅清理本次导出已不再引用的旧版 Next.js 静态文件。
const target = join(dist, assets);
if (relative(await realpath(dist), await realpath(target)) !== join(assets)) {
  throw new Error("静态资源目录不在预期位置，停止清理");
}
for (const entry of await readdir(target, { recursive: true, withFileTypes: true })) {
  if (!entry.isFile()) continue;
  const file = join(entry.parentPath, entry.name);
  if (!current.has(relative(target, file))) await unlink(file);
}
