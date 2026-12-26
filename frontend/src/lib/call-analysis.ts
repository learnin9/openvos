import type { CallAnalysis, CallRecord, titles } from "./access";

type Reason = [label: string, suggestion: string, section?: keyof typeof titles];

// 本机原因来自话单，不能仅凭响应码推断哪一项配置有误。
export const reasons: Record<string, Reason> = {
  out_route: ["未匹配呼出路由", "核对计费账户下的呼出前缀，匹配时使用变换后的路由被叫。", "outbound"],
  in_route: ["未匹配呼入路由", "核对来源中继和接收规则处理后的 DID，并为该组合指定目标。", "inbound"],
  route_off: ["路由已停用", "核对匹配的路由是否应启用。"],
  account_off: ["账户不可用", "核对来源和计费账户的启用、注销状态。", "accounts"],
  phone_off: ["话机不可用", "核对话机是否启用，以及所属账户是否与路由一致。", "extensions"],
  send_off: ["中继无法送话", "检查目标中继的类型、所属账户和送话权限。", "trunks"],
  receive_off: ["中继接收关闭", "核对来源中继的接收权限。", "trunks"],
  outbound_off: ["中继呼出关闭", "核对客户中继的接收权限和主动呼出开关。", "trunks"],
  carrier_off: ["结算账户不可用", "检查出口中继绑定的运营商结算账户是否启用。", "carrierAccounts"],
  monthly_hold: ["月最低消费停服", "核对账户月最低消费、欠款和月结进度。", "accounts"],
  mapping: ["映射目标不可用", "核对号码映射关联的话机、账户和启用状态。", "mappings"],
  dial_error: ["号码变换失败", "按出错阶段检查话机或中继上的拨号规则，先用原号码预览。"],
  invalid_number: ["号码格式错误", "核对上游提供的号码，要求使用 1 至 64 位数字。"],
  trunk_offline: ["动态中继离线", "检查目标中继的注册状态和有效期。", "trunks"],
  sale_group: ["缺少销售费率组", "检查计费账户的销售费率组，以及客户中继是否指定了专用费率。", "accounts"],
  cost_group: ["缺少成本费率组", "检查落地中继或其运营商结算账户绑定的成本费率组。", "trunks"],
  sale_rate: ["销售费率不可用", "按路由号码核对销售费率组、条目启用状态和主被叫前缀。", "rates"],
  cost_rate: ["成本费率不可用", "按成本计费号码核对成本费率组、条目启用状态和主被叫前缀。", "rates"],
  sale_credit: ["客户额度不足", "核对客户余额、信用额度和销售费率首段费用。", "accounts"],
  cost_credit: ["运营商额度不足", "核对运营商结算账户余额、信用额度和成本费率首段费用。", "carrierAccounts"],
  bad_target: ["目标地址无效", "检查目标话机的域名或中继的送话地址、端口和协议。"],
  node_version: ["节点版本不兼容", "请运维人员核对 OpenSIPS 路由脚本与管理端版本。"],
  route_changed: ["路由复核失败", "检查呼叫期间是否修改了路由、设备、账户或号码映射。"],
  over_limit: ["并发已满", "检查中继、话机及映射话机的并发上限和当前占用。", "callMonitor"],
  offline: ["话机离线", "检查目标话机的注册状态和网络连接。", "extensions"],
  dialog: ["会话创建失败", "请运维人员检查信令服务和并发控制日志。"],
  rewrite: ["号码改写失败", "检查送出号码和信令节点的号码改写配置。"],
  no_sdp: ["缺少媒体参数", "检查发起端是否在呼叫时提供了媒体信息。"],
  media: ["媒体分配失败", "检查 RTPengine 服务状态、监听地址和端口。", "settings"],
  relay: ["提交转发失败", "核对目标地址、端口、传输协议和网络连通性。"],
  bad_route: ["路由结果异常", "请运维人员核对信令节点版本和路由服务返回值。"],
};

const responses: Record<number, Reason> = {
  403: ["呼叫被拒绝", "核对目标侧接入权限和号码要求。"],
  404: ["目标未找到", "核对送出被叫及目标侧的路由配置。"],
  408: ["请求超时", "检查目标的网络连通性和响应情况。"],
  480: ["暂不可用", "请核实目标当时的可用状态，无法仅凭响应确定是否离线。"],
  486: ["忙线", "被叫忙，请稍后重试。"],
  488: ["媒体协商失败", "检查双方支持的媒体格式和编码。"],
  503: ["服务不可用", "检查中继和服务节点的可用状态，无法仅凭响应定位故障节点。"],
  603: ["拒接", "本次呼叫被拒接。"],
};

export function failureInfo(c: CallRecord): Reason {
  const reason = c.failureReason;
  if (reason === "route_off") return [reasons.route_off[0], reasons.route_off[1], c.direction];
  if (reason && Object.hasOwn(reasons, reason)) return reasons[reason];
  return responses[c.sipCode] ?? ["未接通", "未记录具体原因，请结合目标状态和呼叫时间排查。"];
}

export function outcome(c: CallRecord) {
  if (c.endedBy === "cancelled") return "已取消";
  if (c.endedBy === "failed") return failureInfo(c)[0];
  if (c.endedAt) {
    if (!c.answeredAt) return "缺少接听记录";
    if (c.endedBy === "caller") return "主叫挂断";
    if (c.endedBy === "callee") return "被叫挂断";
    return "已结束";
  }
  return c.answeredAt ? "已接听" : "已收到请求";
}

export function duration(c: CallRecord) {
  if (!c.answeredAt || !c.endedAt) return "";
  const ms = Date.parse(c.endedAt) - Date.parse(c.answeredAt);
  return ms < 0 ? "待核对" : ms < 1000 ? "不足 1 秒" : Math.floor(ms / 1000) + " 秒";
}

export type FlowRow = { stage: string; detail: string; at?: string; state?: "stop" | "note" };

function stopStage(c: CallRecord) {
  switch (c.failureReason) {
    case "invalid_number": case "outbound_off": case "receive_off": return "接入被拒";
    case "dial_error": case "rewrite": case "mapping": return "号码处理失败";
    case "sale_group": case "sale_rate": case "cost_group": case "cost_rate": return "费率检查失败";
    case "sale_credit": case "cost_credit": case "monthly_hold": return "账户检查失败";
    case "offline": case "trunk_offline": return "目标不可用";
    case "over_limit": return "并发检查失败";
    case "media": case "no_sdp": return "媒体准备失败";
    case "relay": return "转发失败";
    default: return c.rejected ? "选路中止" : "呼叫失败";
  }
}

export function callSteps({ record: c, flow, relayedAt }: CallAnalysis): FlowRow[] {
  const numbers = (caller?: string, called?: string) => "主叫 " + (caller || "—") + " · 被叫 " + (called || "—");
  const rows: FlowRow[] = [{ stage: c.direction === "inbound" ? "收到呼入" : "发起呼出",
    detail: numbers(c.caller, c.called), at: c.createdAt }];
  if (flow) {
    rows.push(...flow.steps);
  } else {
    if (c.direction === "inbound" && c.carrier) rows.push({ stage: "来源中继", detail: c.carrier });
    if (c.routeCaller || c.routeCalled) rows.push({ stage: "路由号码", detail: numbers(c.routeCaller, c.routeCalled) });
    if (c.target) rows.push({ stage: "路由目标", detail: c.target });
  }
  if (!c.rejected && (c.sentCalled || c.sentCaller)) {
    rows.push({ stage: relayedAt ? "送出号码" : "计划送出", detail: numbers(c.sentCaller, c.sentCalled) });
  }
  if (relayedAt && !c.rejected) {
    const address = c.direction === "outbound" && c.trunkIp ? " · " + c.trunkIp : "";
    rows.push({ stage: "提交转发", detail: (c.target || "已交给信令节点转发") + address, at: relayedAt });
  }
  if (c.answeredAt) rows.push({ stage: "已接听", detail: "已收到接听应答", at: c.answeredAt });
  if (c.endedAt) {
    if (c.endedBy === "failed") {
      const code = c.sipCode ? " · 响应 " + c.sipCode : "";
      rows.push({ stage: stopStage(c), state: "stop",
        detail: (flow?.problem || outcome(c)) + code, at: c.endedAt });
    } else if (c.endedBy === "cancelled") {
      rows.push({ stage: "呼叫取消", detail: "接听前已取消", state: "note", at: c.endedAt });
    } else {
      rows.push({ stage: "通话结束", detail: [outcome(c), duration(c)].filter(Boolean).join(" · "),
        state: c.answeredAt ? undefined : "note", at: c.endedAt });
    }
  } else if (!c.answeredAt) {
    rows.push({ stage: "等待结果", detail: "暂无接听或结束记录", state: "note" });
  }
  return rows;
}
