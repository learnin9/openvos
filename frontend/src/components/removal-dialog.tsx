import { Button } from "@heroui/react";
import { X } from "lucide-react";
import { useEffect, useState } from "react";
import { Removable, RemovalCheck, request, titles } from "../lib/access";
import { money } from "../lib/reports";
import { useDialog } from "./use-dialog";

export type RemovalTarget = { section: Removable; id: string; action: "delete" | "close" | "restore" };

const descriptions = {
  accounts: "永久删除账户并释放编码。此操作无法撤销。",
  extensions: "将同时删除对应的 OpenSIPS 订户和注册凭据，历史话单保留。",
  trunks: "将解除该中继的绑定，保留费率组、结算账户及历史账务。已有运营商话单的编码不能用于新中继。",
  inbound: "删除后可重新配置该来源中继和 DID。",
  outbound: "删除后可重新配置该账户的前缀和优先级。",
  mappings: "删除后可重新绑定主叫、话机和呼出被叫。",
};

export function RemovalDialog({ target, onClose, saved }: {
  target: RemovalTarget; onClose: () => void; saved: (message: string) => void;
}) {
  const { section, id } = target;
  const { dialog, close } = useDialog(onClose);
  const [action, setAction] = useState(target.action);
  const [check, setCheck] = useState<RemovalCheck>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const title = { delete: "删除", close: "注销", restore: "恢复" }[action] + titles[section];
  useEffect(() => {
    const controller = new AbortController();
    request(`${section}/${id}/delete-check`, "GET", undefined, controller.signal)
      .then(result => { if (!controller.signal.aborted) setCheck(result); })
      .catch(err => { if (!controller.signal.aborted) setError(err.message); });
    return () => controller.abort();
  }, [id, section, attempt]);

  const allowed = check && !error && (action === "restore" ? check.closed :
    action === "close" ? check.canClose : !check.blockers.length);
  async function confirm() {
    if (!check || !allowed || busy) return;
    setBusy(true);
    try {
      const query = "?revision=" + check.revision;
      if (action === "delete") await request(`${section}/${id}${query}`, "DELETE");
      else await request("accounts/" + id + "/closed" + query, "PUT", { closed: action === "close" });
      saved({ delete: "已删除" + titles[section], close: "账户已注销", restore: "账户已恢复，当前为停用状态" }[action]);
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  }

  return <dialog ref={dialog} aria-labelledby="removal-title" onCancel={e => { e.preventDefault(); if (!busy) close(); }}>
    <form onSubmit={e => e.preventDefault()}>
      <header><h2 id="removal-title">{title}</h2>
        <button type="button" aria-label="关闭" onClick={close} disabled={busy}><X size={20} /></button>
      </header>
      <div className="dialog-body">
        {!check && !error && <p role="status">正在核对关联记录…</p>}
        {check && <>
          <strong>{check.label}</strong>
          {!error && action === "restore" && !check.closed && <p>此账户已恢复，请刷新账户列表。</p>}
          {!allowed && !error && action !== "restore" && <>
            <p>暂时无法{title}，请先处理以下项目。</p>
            <ul className="removal-blockers">{check.blockers.filter(item => action === "delete" || !item.deleteOnly).map(item =>
              <li key={item.message}>
                <span>{item.message}{item.count ? " · " + item.count + " 条" : ""}</span>
                {item.resource && <a className="row-edit" href={`#${item.resource}?related=${section}/${id}`}>查看</a>}
              </li>)}</ul>
          </>}
          {allowed && <p>{action === "delete" ? descriptions[section] : action === "restore"
            ? "恢复后仍为停用状态，启用后可重新接入业务。"
            : `当前余额 ${check.balance ? money(check.balance) : "—"} 元。注销后保留账户编码、余额、话单和流水，禁止新充值，未结算通话仍会扣费。可在「已注销」中恢复。`}</p>}
        </>}
        {error && <div role="alert">{error}</div>}
      </div>
      <footer>
        <Button type="button" variant="tertiary" isDisabled={busy} onPress={close}>取消</Button>
        {(error || check?.unavailable) && <Button type="button" onPress={() => {
          setCheck(undefined); setError(""); setAttempt(n => n + 1);
        }}>重新检查</Button>}
        {check?.canClose && !error && action === "delete" && !allowed &&
          <Button type="button" onPress={() => setAction("close")}>注销账户</Button>}
        {allowed && <Button type="button" variant={action === "delete" ? "danger" : "primary"}
          isDisabled={busy} onPress={confirm}>{busy ? "正在处理…" : "确认" + title}</Button>}
      </footer>
    </form>
  </dialog>;
}
