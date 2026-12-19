import { useLayoutEffect, useRef } from "react";

// 在 React 移除节点前关闭原生对话框，让浏览器将焦点还给触发按钮。
export function useDialog(onClose: () => void, open = true) {
  const dialog = useRef<HTMLDialogElement>(null);
  const trigger = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    const el = dialog.current;
    if (!open || !el) return;
    trigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    el.showModal();
    const first = el.querySelector<HTMLElement>("input:enabled:not([type=hidden]), select:enabled");
    first?.focus({ preventScroll: true });
    if (first instanceof HTMLInputElement && first.name === "creditLimit") first.select();
    return () => {
      el.close();
      trigger.current?.focus({ preventScroll: true });
    };
  }, [open]);

  function finish(done: (button: HTMLElement | null) => void) {
    const el = dialog.current;
    if (!el?.open || el.inert) return;
    el.inert = true;
    el.classList.add("closing");
    const animations = el.getAnimations();
    if (!animations.length) return done(trigger.current);
    void Promise.allSettled(animations.map(a => a.finished)).then(() => {
      if (el.open) done(trigger.current);
    });
  }
  return { dialog, close: () => finish(onClose), finish };
}
