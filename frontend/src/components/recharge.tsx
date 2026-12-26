import { Button } from "@heroui/react";
import { X } from "lucide-react";
import { FormEvent, useLayoutEffect, useRef, useState } from "react";
import { useDialog } from "./use-dialog";
import { Access, Recharge, request } from "../lib/access";
import { money } from "../lib/reports";

function newReference() {
  const bytes = crypto.getRandomValues(new Uint8Array(12));
  return "RC-" + Array.from(bytes, v => v.toString(16).padStart(2, "0")).join("").toUpperCase();
}

type Props = {
  access: Access; carrier: boolean; initialId: string; close: () => void; saved: () => void;
};

export function RechargeDialog({ access, carrier, initialId, close: onClose, saved }: Props) {
  const { dialog, close } = useDialog(onClose);
  const [accountId, setAccountId] = useState(initialId);
  const [amount, setAmount] = useState("");
  const [reference, setReference] = useState(newReference);
  const [note, setNote] = useState("");
  const [review, setReview] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [receipt, setReceipt] = useState<{ entry: Recharge; replayed: boolean }>();
  const heading = useRef<HTMLHeadingElement>(null);
  const amountInput = useRef<HTMLInputElement>(null);
  const accounts = carrier ? access.carrierAccounts : access.accounts;
  const account = accounts.find(a => a.id === accountId);
  const title = carrier ? "运营商充值" : "客户充值";
  const label = (a: typeof accounts[number]) => ("number" in a ? a.number : a.code) + " · " + a.name;

  useLayoutEffect(() => {
    if (review) heading.current?.focus();
    else if (amountInput.current?.value) amountInput.current.focus();
  }, [review, receipt]);

  function check(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (review || !account || dialog.current?.inert) return;
    if (!/[1-9]/.test(amount)) { setError("充值金额必须大于 0 元"); return; }
    setError("");
    setReview(true);
  }

  async function confirm() {
    if (!review || busy || !account || receipt || dialog.current?.inert) return;
    setError("");
    setBusy(true);
    try {
      const target = "number" in account
        ? { carrierAccountId: accountId, carrierName: account.name, carrierNumber: account.number }
        : { accountId };
      setReceipt(await request("recharges", "POST", { ...target, amount, reference, note }));
      saved();
    } catch (err) {
      setError((err as Error).message || "入账结果未知");
    } finally { setBusy(false); }
  }
  return <dialog ref={dialog} aria-labelledby="credit-title" onCancel={e => { e.preventDefault(); if (!busy) close(); }}>
    <form onSubmit={check}>
      <header><h2 id="credit-title" ref={heading} tabIndex={-1} aria-describedby={review && !receipt ? "credit-review" : undefined}>
        {receipt ? title + "回执" : review ? "确认" + title : title}</h2>
        <button type="button" aria-label="关闭" onClick={close} disabled={busy}><X size={20} /></button>
      </header>
      {receipt ? <>
        <div className="dialog-body">
          <div className="result" role="status">{receipt.replayed ? "此单已入账，本次未重复充值" : "充值成功"}</div>
          <div className="receipt">
            <div>{carrier ? "结算账户" : "客户账户"} <b>{receipt.entry.accountCode}{receipt.entry.carrierName && " · " + receipt.entry.carrierName}</b></div>
            <div>充值金额 <b>+{money(receipt.entry.amount)} 元</b></div>
            <div>本笔入账前 <b>{money(receipt.entry.balanceBefore)} 元</b></div>
            <div>本笔入账后 <b>{money(receipt.entry.balanceAfter)} 元</b></div>
            <div>充值单号 <b>{receipt.entry.reference}</b></div>
          </div>
        </div>
        <footer><Button type="button" onPress={close}>完成</Button></footer>
      </> : <>
        <div className="dialog-body" key={review ? "review" : "entry"}>
          {review ? <>
            <div className="receipt" id="credit-review">
              <div>{carrier ? "结算账户" : "客户账户"} <b>{account && label(account)}</b></div>
              <div>充值金额 <b className="credit">+{amount} 元</b></div>
              <div>充值单号 <b>{reference}</b></div>
              <div>备注 <b>{note || "—"}</b></div>
            </div>
            <p>{carrier ? "请核实已向上家付款。确认后仅增加本系统结算余额，不会向上家转账。" : "确认后立即增加账户余额并保留流水。请核实收款金额和账户。"}</p>
          </> : <>
            <label>充值账户<select required value={accountId} onChange={e => setAccountId(e.target.value)}>
              <option value="">请选择账户</option>
              {accounts.map(a => <option key={a.id} value={a.id}>{label(a)}{a.enabled ? "" : "（已停用）"}</option>)}
            </select></label>
            {account && <p>{account.billingMode === "prepaid" ? "预付费" : "后付费"} · 当前余额 {money(account.balance)} 元</p>}
            <label>充值金额（元）<input ref={amountInput} inputMode="decimal" required pattern="[0-9]{1,6}([.][0-9]{1,6})?" placeholder="0.00"
              value={amount} onChange={e => { setAmount(e.target.value); setError(""); }} /></label>
            <p>单笔小于 100 万元，最多 6 位小数。</p>
            <label>充值单号<input name="reference" required autoComplete="off" maxLength={64} pattern="[A-Za-z0-9_.\-]+"
              value={reference} onChange={e => setReference(e.target.value)} /></label>
            <p>可填写{carrier ? "付款" : "收款"}凭证号。客户与运营商共用单号，重试请沿用原单号。</p>
            <label>备注<input maxLength={200} value={note} placeholder="选填，例如银行转账" onChange={e => setNote(e.target.value)} /></label>
          </>}
        </div>
        {error && <div role="alert">{error}{review && "。如未收到回执，请按原单号查询流水或重试。"}</div>}
        <footer>
          <Button type="button" variant="tertiary" isDisabled={busy} onPress={() => {
            if (review) { setReview(false); setError(""); } else close();
          }}>{review ? "返回修改" : "取消"}</Button>
          {review ? <button type="button" className="button button--primary" disabled={busy}
            onClick={event => { if (event.detail < 2) void confirm(); }}>{busy ? "正在入账…" : "确认入账"}</button>
            : <Button type="submit">核对充值</Button>}
        </footer>
      </>}
    </form>
  </dialog>;
}
