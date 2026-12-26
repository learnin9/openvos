import { Button } from "@heroui/react";
import { TriangleAlert } from "lucide-react";
import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { request, type OpenSIPSMemory } from "../lib/access";
import { useDialog } from "./use-dialog";

const path = "system/opensips-memory";
const maxMiB = 2_147_483_647;
const fields = [
  { key: "sharedMB", name: "S_MEMORY", label: "共享内存" },
  { key: "packageMB", name: "P_MEMORY", label: "每进程私有内存" },
] as const;

function MemoryConfirm({ current, draft, cancel, save }: {
  current: OpenSIPSMemory; draft: OpenSIPSMemory; cancel: () => void; save: () => void;
}) {
  const { dialog, close } = useDialog(cancel);
  return createPortal(<dialog ref={dialog} className="sip-restart-dialog sip-memory-dialog"
    aria-labelledby="sip-memory-confirm-title" aria-describedby="sip-memory-impact"
    onCancel={event => { event.preventDefault(); close(); }}>
    <form onSubmit={event => { event.preventDefault(); if (!dialog.current?.inert) save(); }}>
      <header><h2 id="sip-memory-confirm-title">保存 OpenSIPS 启动内存参数？</h2></header>
      <div className="dialog-body">
        <p className="sip-config-risk" id="sip-memory-impact"><TriangleAlert size={18} aria-hidden />
          <span>参数过低或内存不足可能导致 OpenSIPS 无法启动、进程异常退出或通话异常。私有内存按进程分配，请结合工作进程数和主机可用内存核对。</span>
        </p>
        <table className="sip-memory-changes">
          <thead><tr><th scope="col">参数</th><th scope="col">当前配置</th><th scope="col">保存后</th></tr></thead>
          <tbody>{fields.map(({ key, name }) =>
            <tr key={key}><th scope="row"><code>{name}</code></th><td>{current[key]} MiB</td><td>{draft[key]} MiB</td></tr>)}</tbody>
        </table>
        <p>确认后写入 <code>/etc/default/opensips</code>，在下次重启 OpenSIPS 时生效。</p>
      </div>
      <footer>
        <Button type="button" variant="tertiary" autoFocus onPress={close}>取消</Button>
        <Button type="submit" variant="danger">确认保存</Button>
      </footer>
    </form>
  </dialog>, document.body);
}

export function OpenSIPSMemoryPanel() {
  const [current, setCurrent] = useState<OpenSIPSMemory>();
  const [inputs, setInputs] = useState({ sharedMB: "", packageMB: "" });
  const [pending, setPending] = useState<OpenSIPSMemory>();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const edited = current && fields.some(({ key }) => Number(inputs[key]) !== current[key]);

  function show(settings: OpenSIPSMemory) {
    setCurrent(settings);
    setInputs({ sharedMB: String(settings.sharedMB), packageMB: String(settings.packageMB) });
  }

  async function run(label: string, action: () => Promise<void>) {
    if (busy) return;
    setBusy(label);
    setMessage("");
    setError("");
    try { await action(); }
    catch (err) { setError((err as Error).message); }
    finally { setBusy(""); }
  }

  function load() {
    void run("正在读取启动参数…", async () => show(await request(path)));
  }
  useEffect(load, []);

  function confirmSave() {
    if (!pending) return;
    const settings = pending;
    setPending(undefined);
    void run("正在保存启动参数…", async () => {
      show(await request(path, "PUT", { ...settings, confirmed: true }));
      setMessage("启动内存参数已保存，下次重启 OpenSIPS 时生效。");
    });
  }

  return <section className="records settings-card sip-memory-card" aria-labelledby="sip-memory-title">
    <header><h2 id="sip-memory-title">OpenSIPS 启动内存</h2><small>/etc/default/opensips</small></header>
    <p id="sip-memory-guide">按节点容量手动填写，单位为 MiB。共享内存由各进程共用，私有内存按进程分配。保存后在下次重启时生效。</p>
    <div className="sip-config-guide">
      <p className="sip-config-risk"><TriangleAlert size={16} aria-hidden />
        调整不当可能导致 OpenSIPS 无法启动或通话异常。保存前请核对变更。
      </p>
    </div>
    <form aria-describedby="sip-memory-guide" onSubmit={event => {
      event.preventDefault();
      if (!current || !edited || busy) return;
      const sharedMB = Number(inputs.sharedMB), packageMB = Number(inputs.packageMB);
      if ([sharedMB, packageMB].some(value => !Number.isInteger(value) || value < 1 || value > maxMiB)) {
        setError("共享内存和每进程私有内存都须填写正整数，且不超过 2147483647 MiB。");
        return;
      }
      setPending({ sharedMB, packageMB, revision: current.revision });
    }}>
      {current && <div className="settings-fields">
        {fields.map(({ key, name, label }) => <label key={key}>
          <span>{label} <code>{name}</code></span>
          <input name={name} type="text" inputMode="numeric" pattern="[0-9]+" maxLength={10}
            required readOnly={Boolean(busy)} value={inputs[key]}
            onChange={event => { setInputs({ ...inputs, [key]: event.target.value }); setError(""); setMessage(""); }} />
          <small>文件当前值 {current[key]} MiB</small>
        </label>)}
      </div>}
      {error && <div role="alert">{error}</div>}
      {(busy || message) && <p role="status">{busy || message}</p>}
      <div className="actions">
        {current && <Button type="submit" isDisabled={Boolean(busy) || !edited}>核对并保存</Button>}
        <Button type="button" variant="tertiary" isDisabled={Boolean(busy)}
          onPress={() => { if (!edited || window.confirm("重新读取会丢弃当前输入，继续吗？")) load(); }}>重新读取</Button>
      </div>
    </form>
    {pending && current && <MemoryConfirm current={current} draft={pending}
      cancel={() => setPending(undefined)} save={confirmSave} />}
  </section>;
}
