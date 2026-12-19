import { Button } from "@heroui/react";
import { X } from "lucide-react";
import { FormEvent, useState } from "react";
import { useDialog } from "./use-dialog";
import { Account, Recharge, request } from "../lib/access";

function newReference() {
  const bytes = crypto.getRandomValues(new Uint8Array(12));
  return "RC-" + Array.from(bytes, v => v.toString(16).padStart(2, "0")).join("").toUpperCase();
}

type Props = {
  accounts: Account[]; initialId: string; close: () => void; saved: () => void;
};

export function RechargeDialog({ accounts, initialId, close: onClose, saved }: Props) {
  const { dialog, close } = useDialog(onClose);
  const [accountId, setAccountId] = useState(initialId);
  const [amount, setAmount] = useState("");
  const [reference, setReference] = useState(newReference);
  const [note, setNote] = useState("");
  const [review, setReview] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [receipt, setReceipt] = useState<{ entry: Recharge; replayed: boolean }>();
  const account = accounts.find(a => a.id === accountId);

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || !account || receipt || dialog.current?.inert) return;
    setError("");
    if (!review) {
      if (!/[1-9]/.test(amount)) { setError("充值金额必须大于 0 元"); return; }
      setReview(true);
      return;
    }
    setBusy(true);
    try {
      setReceipt(await request("recharges", "POST", { accountId, amount, reference, note }));
      saved();
    } catch (err) {
      setError((err as Error).message || "入账结果未知");
    } finally { setBusy(false); }
  }
  return <dialog ref={dialog} aria-labelledby="credit-title" onCancel={e => { e.preventDefault(); if (!busy) close(); }}>
    <form onSubmit={submit}>
      <header><h2 id="credit-title">{receipt ? "充值回执" : review ? "确认人工充值" : "人工充值"}</h2>
        <button type="button" aria-label="关闭" onClick={close} disabled={busy}><X size={20} /></button>
      </header>
      {receipt ? <>
        <div className="dialog-body">
          <div className="result" role="status">{receipt.replayed ? "此单已入账，本次未重复充值" : "充值成功"}</div>
          <div className="receipt">
            <div>账户 <b>{receipt.entry.accountCode}</b></div>
            <div>充值金额 <b>+{receipt.entry.amount} 元</b></div>
            <div>本笔入账前 <b>{receipt.entry.balanceBefore} 元</b></div>
            <div>本笔入账后 <b>{receipt.entry.balanceAfter} 元</b></div>
            <div>充值单号 <b>{receipt.entry.reference}</b></div>
          </div>
        </div>
        <footer><Button type="button" onPress={close}>完成</Button></footer>
      </> : <>
        <div className="dialog-body" key={review ? "review" : "entry"}>
          {review ? <>
            <div className="receipt">
              <div>充值账户 <b>{account?.code} · {account?.name}</b></div>
              <div>充值金额 <b className="credit">+{amount} 元</b></div>
              <div>充值单号 <b>{reference}</b></div>
              <div>备注 <b>{note || "—"}</b></div>
            </div>
            <p>确认后立即增加账户余额并保留流水。请核实收款金额和账户。</p>
          </> : <>
            <label>充值账户<select required value={accountId} onChange={e => setAccountId(e.target.value)}>
              <option value="">请选择账户</option>
              {accounts.map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}{a.enabled ? "" : "（已停用）"}</option>)}
            </select></label>
            {account && <p>{account.billingMode === "prepaid" ? "预付费" : "后付费"} · 当前余额 {account.balance} 元</p>}
            <label>充值金额（元）<input inputMode="decimal" required pattern="[0-9]{1,6}([.][0-9]{1,6})?" placeholder="0.00"
              value={amount} onChange={e => { setAmount(e.target.value); setError(""); }} /></label>
            <p>单笔小于 100 万元，最多 6 位小数。</p>
            <label>充值单号<input required autoComplete="off" maxLength={64} pattern="[A-Za-z0-9_.\-]+"
              value={reference} onChange={e => setReference(e.target.value)} /></label>
            <p>可填写收款凭证号。重试同一笔充值时请沿用原单号。</p>
            <label>备注<input maxLength={200} value={note} placeholder="选填，例如银行转账" onChange={e => setNote(e.target.value)} /></label>
          </>}
        </div>
        {error && <div role="alert">{error}{review && "。如未收到回执，请按原单号查询流水或重试。"}</div>}
        <footer>
          <Button type="button" variant="tertiary" isDisabled={busy} onPress={() => {
            if (review) { setReview(false); setError(""); } else close();
          }}>{review ? "返回修改" : "取消"}</Button>
          <Button type="submit" isDisabled={busy}>{busy ? "正在入账…" : review ? "确认入账" : "核对充值"}</Button>
        </footer>
      </>}
    </form>
  </dialog>;
}
