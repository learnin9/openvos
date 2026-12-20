import type { ReactNode, Ref } from "react";

export function RecordScroll({ children, label, ref }: {
  children: ReactNode;
  label: string;
  ref?: Ref<HTMLDivElement>;
}) {
  return <div ref={ref} className="record-scroll" tabIndex={0} role="region" aria-label={label}>
    {children}
  </div>;
}
