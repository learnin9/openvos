import { ChevronLeft, ChevronRight, ChevronsLeft, ChevronsRight } from "lucide-react";
import type { Pagination } from "../lib/access";
import type { ReactNode } from "react";

export const defaultPageSize = 20;

export function PageSizeSelect({ size, onChange }: { size: number; onChange: (size: number) => void }) {
  return <select className="page-size" aria-label="每页条数" value={size} onChange={e => onChange(Number(e.target.value))}>
    {[10, 20, 50, 100].map(size => <option value={size} key={size}>每页 {size} 条</option>)}
  </select>;
}

export function PageControls({ pagination, go, label, sizeSelect }: {
  pagination: Pagination; go: (page: number) => void; label: string; sizeSelect?: ReactNode;
}) {
  const { page, pages, total } = pagination;
  let numbers: number[];
  if (pages <= 7) numbers = Array.from({ length: pages }, (_, i) => i + 1);
  else if (page <= 4) numbers = [1, 2, 3, 4, 5, 0, pages];
  else if (page >= pages - 3) numbers = [1, 0, pages - 4, pages - 3, pages - 2, pages - 1, pages];
  else numbers = [1, 0, page - 1, page, page + 1, 0, pages];

  return <footer className="pagination">
    <span>共 {total.toLocaleString("zh-CN")} 条</span>
    {sizeSelect}
    <nav aria-label={label}>
      <button type="button" disabled={page === 1} onClick={() => go(1)} aria-label="首页"><ChevronsLeft size={17} /></button>
      <button type="button" disabled={page === 1} onClick={() => go(page - 1)} aria-label="上一页"><ChevronLeft size={17} /></button>
      {numbers.map((number, i) => number === 0 ? <span key={`gap-${i}`} aria-hidden="true">…</span> :
        <button type="button" key={number} aria-label={`第 ${number} 页`} aria-current={number === page ? "page" : undefined}
          onClick={() => go(number)}>{number}</button>)}
      <button type="button" disabled={page === pages} onClick={() => go(page + 1)} aria-label="下一页"><ChevronRight size={17} /></button>
      <button type="button" disabled={page === pages} onClick={() => go(pages)} aria-label="末页"><ChevronsRight size={17} /></button>
    </nav>
  </footer>;
}
