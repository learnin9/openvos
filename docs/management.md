# OpenVOS 系统管理端开发与注册联调

[返回 README](../README.md) · [数据库初始化](./database.md) · [信令配置与发布](./opensips-configuration.md)

## 首批功能

对照 [VOS3000 操作指南](./VOS3000_Chinese_Manual_2.1.9.07_%28VOS3000.Com%29-vos300021907.pdf)的业务场景和[首版技术评估](./technical-assessment.md)，以下页码为手册印刷页码。

| 手册范围 | 当前操作 | 生效范围 |
| --- | --- | --- |
| 普通账户，第 14–15、24 页 | 创建唯一编码的账户，设置付费模式、销售费率组、欠费额度与启停状态，查看余额和接入数量 | 停用后拒绝新注册。付费呼出按余额与欠费额度放行，挂断后按话单应收扣款 |
| 话机与在线话机，第 80–81、95 页 | 新增和编辑号码、域名、密码、账户归属和启停，查看注册状态 | 变更原生订户时与业务记录在同一事务更新，冲突整体回滚。数据库注册入口在 Digest 通过后查启用状态 |
| 落地、对接网关，第 29–30、52 页 | 配置运营商或客户中继的对端 IP、端口、协议及允许方向。可在高级设置中单独指定来话来源 | OpenSIPS 读取运营商中继配置，进行 OPTIONS 探测及呼入来源匹配 |
| 话务批发，第 230–233 页 | 呼入以来源运营商和完整 DID 绑定同一账户的话机或客户中继。呼出按账户匹配最长前缀，再按优先级降序选出口 | OpenSIPS 实时读取路由，运营商来话按 DID 转发，注册话机在 INVITE 鉴权后向运营商送话 |

各列表支持搜索、状态筛选、分页、新增和启停。话机行的「编辑」可更新原记录。只改归属或启停时密码可留空，改号码或域名时须提供注册密码。停用话机或账户不会清除已有 Contact。在线状态表示 `opensips.location` 存在未过期的记录。话机管理页可见时每秒自动读取在线状态，切回页面时立即读取。隔离联调的回环入口使用内存位置表。

分页列表默认每页 20 条，可切换为 10、20、50 或 100 条。底部显示查询结果总数，支持按页码跳转、翻页及直达首页和末页。修改筛选条件或每页条数后返回首页。

新增账户时，账户编码须唯一，长度为 1 至 64 个字符，可使用汉字、英文字母、数字、点、横线或下划线，例如 `广州电信-A02`。保存后不能修改编码。

账户管理可按预付费或后付费筛选，余额和欠费额度各可选「大于」或「小于」，金额单位为元，最多 6 位小数。中继管理的「对端 IP」接受完整 IPv4 或 IPv6，匹配来话来源或出话对端。两页的筛选条件都可与关键词和状态叠加使用。

新增或编辑话机时，可用「随机复杂密码」生成新密码，在保存前用「复制」录入话机。编辑表单的密码字段默认留空，已保存的注册密码无法查看或复制。

中继行的「编辑」可修改原记录的编码、地址、协议、方向权限、角色和所属账户。修改地址后，运营商来话来源匹配立即读取新配置，主动探测在下一轮使用新对端。中继被路由引用时，需先调整相关路由才能改变角色或所属账户。

呼入、呼出路由列表均可在「操作」列点击「编辑」，保存后保留路由 ID。呼入可修改所属账户、来源运营商、完整 DID、目标类型、呼入目标和启停状态。切换账户或目标类型后要重新选择目标，下一次来话按新配置匹配。呼出可修改所属账户、出口运营商、号码前缀、优先级和启停状态，保存后可通过「匹配预览」验证。新发起的分机呼叫使用更新后的规则。

中继列表的「OPTIONS 状态」每秒自动刷新。最近两分钟内，主动探测收到对端 `200 OK` 且本节点应答过对端的 OPTIONS 时，显示「双向正常」。若最新主动探测失败，则显示「主动探测失败」。结果保存在管理进程内存中，重启后重新采集。

### 通话并发上限

在「中继管理」或「话机管理」新增、编辑记录时填写「并发上限（路）」。每条运营商中继、每条客户中继和每部话机独立设置。接口字段 `maxCalls` 接受 0 至 65535 的整数，默认 0 表示不限。保存后下一通新呼叫使用新值。调低上限不会中断已有通话。

每通呼叫在同一 OpenSIPS 节点的两端各占一路。运营商呼入时检查来源运营商和目标话机或客户中继，话机呼出时检查主叫话机和出口运营商。呼入和呼出合计，从准备转发初始 INVITE 开始占用，包含振铃和接通阶段。呼叫失败、取消完成、挂断或对话超时后释放。注册、OPTIONS 和同一事务的重传不额外占用。

任一端达到上限时，OpenSIPS 在申请媒体和向下游发送 INVITE 前返回以下响应。该次呼叫记为失败，不扣费。分机离线仍返回 `480 Extension Unavailable`。

本机上报 480 事件时通过 `reason=over_limit` 或 `reason=offline` 区分并发已满和话机离线。管理端启动时自动补齐业务话单及归档月表的 `failure_reason` 字段。列表与导出根据实际原因展示，历史记录和未标明原因的下游 480 仍按普通失败处理。回退路由时可恢复原来仅上报状态码的配置，保留已写入的原因。

```sip
SIP/2.0 480 over limit
Reason: SIP;cause=480;text="over limit"
```

首次启用需[同步更新管理端和 OpenSIPS 配置](./debian13.md#通话并发控制)。后续只改上限无需重启服务。

## 计费管理

**呼入免费，分机呼出核算客户应收和运营商成本。** 接听并挂断后按客户应收扣减账户余额，运营商成本和毛利保存在话单中。

### 费率设置

1. 在「计费管理 → 费率设置」分别新增「客户销售」和「运营商落地」两类费率组。组的类型固定，可编辑名称和启停状态。
2. 选中费率组，点击「新增费率」。按每段填写秒数和费用，金额单位为元，最多 6 位小数。主被叫前缀均可留空，表示不限。仅匹配启用的条目，先取最长被叫前缀，同长度再取最长主叫前缀。同组内的前缀组合不可重复。主叫前缀只参与定价，不决定账户归属。
3. 点击「绑定费率」，给客户账户绑定销售价，给运营商中继绑定专用成本价。话机和客户中继默认使用账户销售价。客户中继可单独指定销售组，解除后恢复继承。运营商中继未直接绑定成本价时，使用结算账户的默认成本价。也可在账户或中继行的操作区直接点击「绑定费率」。
4. 「呼出试算」手动指定账户、呼出来源、落地中继、号码及接通秒数，不检查实际路由与在线状态。主叫留空只匹配不限主叫的条目。任一侧组缺失、停用或无匹配均提示错误。客户中继指定组不可用时不会退回账户价。零价要明确填 0。

例：客户每 6 秒收 0.012 元，运营商每 60 秒收 0.05 元，双方均将首段、续段设成各自相同的时长和价格。通话 61 秒时，客户计 66 秒，应收 0.132 元，运营商计 120 秒，成本 0.100 元，毛利 0.032 元。时长为 0 表示未接通，双方均为零。

### 人工充值与流水

新账户及原先没有余额字段的账户初始余额为 0 元。预付费与后付费账户均支持人工充值和通话扣费。停用不影响财务入账。

1. 线下收款后，在「账户管理」对应行点「充值」，或在「计费管理 → 充值流水」点击「人工充值」并选定账户。
2. 单笔金额大于 0 且小于 100 万元，最多 6 位小数。单号由页面生成，也可改填唯一的收款凭证号，限 64 位字母、数字、点、横线和下划线。备注可留空。核对账户、金额与单号后点击「确认入账」。
3. 在「充值流水」按账户和完整单号查询操作员、入账时间、金额及变动前后余额。**提交后未收到回执，先按原单号查账。** 同一单号、账户、金额、备注重试返回原回执，换单号会按另一笔充值处理。单号已占用但内容不同返回冲突。

### 欠费额度

在「账户管理」的操作列点击「额度」。账户余额加欠费额度为允许新呼出使用的金额。新老账户欠费额度默认 0 元，预付费和后付费均可单独设置。若余额为 −800 元、额度为 1,000 元，还可用 200 元发起付费呼出。新呼叫的首段必须有足够额度，首段免费且续段收费时仍需有可用额度。达到限额后付费呼出返回 SIP `402`。充值或调整额度后，新呼叫即时重新判断。首段和续段均为零价的呼出、免费呼入不受欠费额度限制。

该额度用于新呼出授权。进行中的通话按实际应收扣费，并发或长通话可能让余额暂时低于欠费下限。手册第 19 页所述的防透支预支属于通话中的额度控制，需配合冻结、续额与终止通话。当前金额依据接听和挂断事件核算。

### 呼叫记录

手机端通过「筛选」展开方向、账户、时长、IP 和每页条数，点击「详情」可查看收起的中继及核算信息。

「呼叫记录」默认显示北京时间当天的呼叫。点击时间范围可选择同月内的起始和结束时间（含首尾秒），也可选整月。今天、本周、近 7 天、近 30 天和本月可快捷填入，跨月的快捷范围从本月 1 日起算。每页默认 20 条，可切换为 10、20、50 或 100 条。表格内滚动时，筛选区和分页在表格外。未设置账期、账户或明细筛选时，今日第一页在页面可见期间每 3 秒刷新。运营商呼入或注册话机呼出的初始 INVITE 命中有效路由后写入一行。未命中路由、路由预览和费率试算均不生成记录。

支持组合查询方向、账户、主叫、被叫、最低接通秒数和中继 IP。号码默认精确匹配，`*` 可代替任意字符，例如 `135*` 匹配前缀，`*135*` 匹配包含 `135` 的号码。接通时长由接听到结束的时间计算，未结束或未接听的话单不会匹配最低时长。中继 IP 支持 IPv4 和 IPv6 精确匹配，呼入显示运营商来话地址，呼出显示落地目标地址，已有话单没有地址时显示为空。客户视图和客户导出文件保留客户字段。汇总与导出沿用已提交的筛选条件。

「来源 / 落地中继」一列在呼入时显示来源中继及转接的分机或客户中继，在呼出时显示落地中继。点击「详情」可见账户、中继、目标、Call-ID、INVITE 响应、接听及结束时间。OpenSIPS 通过同机回环异步上报事件，Go 以记录 ID 和 Call-ID 关联。成功应答写接听时间，BYE 写结束时间及挂断方，取消、忙线、分机离线等保留失败结果。列表按管理端收到事件的时间估算时长。

分机发起呼出时，话单保存当时的账户和两侧费率。双方费率须有效才能送话。收到接听及挂断事件后，按两侧计费周期分别取整，并在同一事务保存话单金额、扣减客户余额和写入扣费流水。话单详情可查看两侧计费时长、扣费时间和扣费前后余额。同一话单只能扣费一次。取消、未接通和明确零价的呼出不产生扣费。只有接听事件的呼出仍显示「待挂断」。升级前已完成的呼出保留核算结果，历史账目不自动补扣。

### 运营商结算账户与对账

1. 在「计费管理 → 运营商结算账户」录入运营商名称、上家账单账号和默认成本费率组。一个结算账户可绑定多个落地中继。参考 VOS3000 手册印刷页第 31 页的落地网关结算账户。
2. 在「中继管理」的运营商行直接点击「绑定结算账户」选择账户。中继直接绑定的成本费率优先，解除直接费率绑定后使用结算账户的默认费率。试算与实际呼出遵循同一规则。
3. 在「呼叫记录」选择运营商结算账户及今日或指定月份，点击「汇总」可查看全部匹配记录的客户应收、运营商核算成本和毛利。

呼出话单保存实际落地中继、发起时的结算账户及送出被叫号码。改名、改费率或重绑中继只影响后续呼叫。历史话单和未绑定中继的呼出可在「未归属结算账户」下筛选，原有成本和扣费记录仍可查看。表内的运营商核算成本来自本系统费率，可用于比对上家提供的账单。

### 导出客户话单和运营商对账单

先选择一个客户账户或运营商结算账户，在话单上方确认时间范围和其他筛选条件，再从「导出」选择 CSV 或 PDF。导出覆盖筛选结果的所有页。时间以北京时间的呼叫发起时间为准，每次限定同一个月。客户话单包含呼叫明细、计费时长和客户应收。运营商对账单包含运营商结算账号、落地信息和核算成本。用 Excel 导入 CSV 时，可将号码和账号列设为文本以保留前导零。

「导出任务」显示排队状态和已处理条数，生成后可下载。CSV 生成单个文件。PDF 每卷最多 2,000 条，多卷通过一个 ZIP 文件下载。文件保留 24 小时，服务重启后需重新提交任务。安装脚本会安装 PDF 所需字体，单独更新程序时可运行 `sudo apt-get install fonts-droid-fallback fonts-dejavu-core`。当前 PDF 提供固定版式，仍可用 PDF 编辑工具修改。需要证明交付件未经修改时，应使用带可信签名的交付流程。

升级时先运行新版 `openvos`，由 GORM 自动补齐业务库。费率、余额、充值只需要管理端更新。采集完整呼入事件还需更新 [routes/inbound.cfg](../opensips/routes/inbound.cfg)，两处回环 URL 均需保留节点实际管理端口，按[部署说明](./debian13.md#运营商呼入联调)检查并加载。旧版 GET 只查询路由，不带 `events=1` 或 `limits=1` 的呼入 POST 只记录请求。需要回退时先恢复旧路由，检查并加载后再回退管理端，保留新增的业务表和字段。

## 系统设置和呼叫监控

在「系统运维 → 系统日志」可按模块、操作类型、结果和来源 IP 查询。日志显示北京时间、操作人、来源 IP、操作对象、结果和可审计的操作详情。充值记录的操作对象显示被充值的账户编码和当前账户名称，悬停可查看充值流水的内部 ID。开户、话机、中继、呼入呼出路由、费率、结算账户、充值以及通知配置的管理端写入都会记日志。充值流水查询也会记录，人工充值的重复提交会标明未重复入账。管理端登录记录含 IP、已解析的登录账号和结果。未进入认证处理的限流请求写入运行日志。来源 IP 沿用管理端的可信代理配置。

程序启动时在 `openvos` 业务库自动创建 `operation_logs`。系统在执行相关操作前登记日志，操作返回后更新结果。登记失败时管理端返回 503，登记后结果写入失败时页面保留「结果待确认」，运行日志记录对应条目及状态。日志记录操作元数据，密码、验证码、会话凭据、请求正文和通知密钥不写入日志。

「系统设置」提供服务状态、信令跟踪、OpenSIPS 配置、RTPengine 配置、管理员密码、SMTP 邮件、企业微信和短信通道。切换标签会保留服务配置草稿及 SMTP 和企业微信尚未提交的表单内容。

「呼叫监控」每 3 秒读取 OpenSIPS 的对话和并发计数，显示主被叫号码、方向、状态、发起时间和接通时长。MI 返回不完整的对话列表时会缩小每次读取的批量。短暂读取失败时页面保留上次数据并标明延迟。部署时按[通话并发控制](./debian13.md#通话并发控制)同步配置并重启 OpenSIPS。管理端需能访问默认的 `/run/opensips/openvos-mi.sock`，可通过管理员身份或 `opensips` 组获得权限。自定义地址可在 `[monitor]` 设置，RTPengine NG 地址须为回环地址。

SMTP 可用 STARTTLS（常见端口 587）或 SSL/TLS（常见端口 465），管理端校验证书。保存配置后输入测试收件邮箱即可试发，成功表示 SMTP 服务器已接收邮件。企业微信可填写群机器人的官方 Webhook，启用后在扣费使账户余额由非负转为负数时异步发送通知。失败最多尝试五次。在欠费期间继续扣费只会产生正常扣费流水。短信通道显示为待接入。

SMTP 密码和机器人密钥加密后保存到业务库。配置目录里的 `openvos-notify.key` 用于解密这两项凭据，第一次保存时由运行账号创建，迁移或备份时须和业务库配套保留。管理页面只显示凭据是否已配置。

### 实时信令跟踪

1. 在「系统运维 → 系统设置 → 信令跟踪」启用开关。仅打开开关不会抓包。管理端每次启动时开关都处于关闭状态。
2. 进入「系统运维 → 信令跟踪」，选择一个运营商中继、客户中继或在线话机，点击「打开终端」，再发起测试呼叫。
3. 用方向键选择对话，按 Enter 查看流程图，Esc 返回列表。按 `p` 暂停或继续，F1 查看帮助，F5 清屏，F6 查看原文，F7 筛选。流程图中按 F2 查看 SDP，F8 切换语法高亮，`s` 压缩显示，`t` 切换报文预览。Shift + Tab 将键盘焦点移出终端。网页禁用保存文件、列设置和程序配置，原生界面仍可能显示对应的按键提示。
4. 点击「停止跟踪」或离开页面结束会话。关闭系统开关会停止正在运行的终端。管理端也会在断线、登录失效或到达 10 分钟时限后回收进程。排障结束后请关闭开关。

每个管理端进程最多运行一个终端。启动时按中继的来话来源和送话地址，或话机当前有效注册的 `received` 地址（为空时用 `contact`）确定 IP、端口及协议。地址变更后需重新打开终端。共享同一网络对端的多个账号可能同时出现，其他对端的信令不会自动拼入流程图。仅支持可解析的明文 SIP 报文。

管理端在独立进程中运行 `sngrep`，无需改动 OpenSIPS 路由。终端循环保留最近 200 个对话，进程虚拟内存上限为 256 MiB，高负载时可能丢包。系统日志记录开关和终端操作，原始报文不入库，关闭后无法回放。报文可能包含号码和鉴权信息，请限制管理端的访问范围并使用 HTTPS 和 WSS。

新版 `install.sh` 会安装依赖，已有 Debian 13 节点可用 `sudo apt-get install sngrep util-linux` 补齐。使用下文的 systemd 部署时，子进程以 `nobody` 运行，只保留抓包所需的 `CAP_NET_RAW`。网页仅能发送预设按键和窗口尺寸，不能指定命令、启动参数或抓包表达式。

反向代理须保留浏览器访问的 Host（含非默认端口）和 Origin，并支持 WebSocket 升级。例如在 Nginx 已有的管理端代理配置中为 `/api/system/sngrep/` 路径设置以下指令，同时保留[客户端 IP 转发设置](#反向代理的客户端-ip)。

```nginx
proxy_http_version 1.1;
proxy_set_header Host $http_host;
proxy_set_header Upgrade $http_upgrade;
proxy_set_header Connection "upgrade";
```

### 在网页测试和发布 OpenSIPS 配置

Debian 13 节点可以在 `openvos.toml` 的 `[opensips_config]` 中设置 `enabled = true`，再重启管理端启用此功能。适用[下文的 systemd 部署](#使用-systemd-启动)及官方 OpenSIPS 4.x 服务。服务须通过 `-f /etc/opensips/opensips.cfg` 加载 `node.cfg`，并将 `/etc/default/opensips` 的 `OPTIONS` 保持为空，避免启动时覆盖测试所用的入口。配置目录和文件须由 root 管理。

在「系统运维 → 系统设置 → OpenSIPS 配置」编辑带语法高亮的 `/etc/opensips/node.cfg` 草稿。支持项目节点模板的监听与通告地址、日志参数和工作进程数。管理员可点击「测试配置」，由服务器以 `opensips` 用户对完整的草稿配置执行 `opensips -C`。测试过程中现有文件和进程照常运行。

测试通过后，需点击「应用并重启」并确认。更改草稿、测试结果过期或磁盘上的配置入口与节点文件发生变化时，需要重新测试。发布时再次检查完整配置，然后替换节点文件、重启 `opensips.service` 并检查 MI 是否响应。重启可能中断通话，请在维护窗口操作。

上一版节点文件保存在 `/etc/opensips/.openvos-node.cfg.previous`。启动或健康检查失败时，系统尝试恢复上一版再重启，并将结果写入系统日志。若需人工恢复，可用该备份和服务日志排查。

### 在网页测试和发布 RTPengine 配置

使用 Debian 13 的 RTPengine 12.5 软件包。在 `openvos.toml` 的 `[rtpengine_config]` 中设置 `enabled = true`，再重启 OpenVOS 管理端。在「系统运维 → 系统设置 → RTPengine 配置」编辑 `/etc/rtpengine/rtpengine.conf`。网页支持项目媒体模板和 Debian 软件包示例中的参数，也可调整媒体接口与通告地址、RTP 端口、内核表号和常用日志参数。

「测试配置」检查配置格式、参数范围、本机媒体接口以及与 `[monitor]` 的 `rtpengine_ng` 是否匹配，并用已安装的软件包解析草稿。测试过程保持线上 RTPengine 运行。测试通过后确认「应用并重启」，系统会应用当前草稿、重启 `rtpengine-daemon.service`，然后检查服务状态和 NG 接口。重启可能中断现有通话的媒体，实际转发和双向通音需在生效后验证。

上一版文件保存在 `/etc/rtpengine/.openvos-rtpengine.conf.previous`，启动或健康检查失败时系统尝试恢复。检测到服务器文件在测试后被修改时，需重新读取并测试。

## 构建与启动

构建使用 Go 1.25+、Node.js 22.13+ 和 pnpm 10.32.1。Windows 可以运行 `install.bat` 进行[一键构建](../README.md#管理端单二进制发布)。启动前按[初始化指南](./database.md)准备本机 MariaDB。Go 使用配置文件指定的账号执行[业务库自动升级](./database.md#业务库自动升级)。在 Debian 13 的仓库根目录运行以下命令。

```sh
(cd frontend && pnpm install --frozen-lockfile && pnpm run build)
cd backend
go test ./...
go build -tags web -o openvos ./cmd/openvos
```

首次运行 `./openvos` 时，如果当前目录没有 `openvos.toml`，程序会生成模板并提示填写后退出。使用 `-config` 可以指定其他文件路径，父目录需已存在。按下表填写后再次运行，敏感值勿提交。[配置模板](../backend/internal/config/openvos.example.toml)

| 配置段 | 设置 |
| --- | --- |
| `[admin]` | `listen_host` 默认为空，监听所有网卡。默认端口为 8080。仅本机访问时设为 `127.0.0.1`。旧配置请移除本段的 `user`、`password` |
| `[database]` | 默认填写初始化生成的 `openvos.cnf` 对应应用账号和密码。`name` 是业务库名，默认 `openvos`。`opensips_name` 是同一实例上的原生库名，默认 `opensips`。使用自定义账号时，需要授予两个库对应的权限 |
| `[log]` | Zap 输出 JSON，Lumberjack 按大小轮转并限制保留天数、备份数，可选压缩。相对路径基于进程工作目录，运行用户需能写入 |

```sh
./openvos -config openvos.toml
```

在浏览器打开服务器地址和管理端口，即可首次登录并按页面提示修改密码。本机可访问 <http://127.0.0.1:8080/>。按实际需要限制防火墙或安全组的访问来源，跨不可信网络访问时使用 HTTPS。

新版安装脚本会部署数据库话机注册入口。旧节点若仍使用回环入口，接入话机前须[启用数据库话机注册](./debian13.md#启用数据库话机注册)。OpenSIPS 通过回环地址访问管理端的注册授权接口，端口应与管理端配置一致。

分开开发时，在 `backend/` 执行 `go run ./cmd/openvos -config openvos.toml`，不带 `web` 标签只提供接口。在 `frontend/` 执行 `pnpm run dev`，访问 <http://127.0.0.1:3000/>，开发服务器将 `/api/` 转发至本机 8080。静态发布时在干净的工作区构建，`pnpm run build` 自动复制 `out/` 至 Go 的嵌入目录，之后重新编译 Go。目标机无需 Node.js。

### 使用 systemd 启动

将 Linux 版程序和已填写的配置放在 `/opt/openvos/openvos` 和 `/opt/openvos/openvos.toml`，并确认程序可执行。服务单元沿用系统服务默认的 root 身份，部署目录、程序和配置应由 root 管理。配置里的相对日志路径从 `/opt/openvos` 解析。

从仓库根目录安装 [openvos.service](../scripts/openvos.service)，检查单元后启动并设为开机启动。

```sh
sudo install -m 0644 "scripts/openvos.service" "/etc/systemd/system/openvos.service"
sudo systemd-analyze verify "/etc/systemd/system/openvos.service"
sudo systemctl daemon-reload
sudo systemctl enable --now openvos.service
```

启动时 systemd 会拉起 OpenSIPS 和 MariaDB，等待它们启动。两项服务均为 `active` 时才运行 OpenVOS，随后由程序验证数据库连接并完成业务库检查。修改配置或升级程序后，用 `sudo systemctl restart openvos.service` 重启。

```sh
systemctl status openvos.service opensips.service mariadb.service --no-pager
sudo journalctl -u openvos.service -n 50 --no-pager
```

### 数据库连接池

业务库和 OpenSIPS 原生库共用同一个连接池，读写共用以下上限。旧配置省略这些字段时采用默认值。

| `[database]` 配置项 | 默认值 | 作用 |
| --- | ---: | --- |
| `max_open_conns` | 24 | 单个 OpenVOS 进程可打开的连接总数 |
| `max_idle_conns` | 6 | 可保留的空闲连接数，设为 0 时不保留 |
| `conn_max_lifetime_seconds` | 300 | 连接的最长使用时间，设为 0 时不限 |
| `conn_max_idle_time_seconds` | 0 | 连接的最长空闲时间，0 表示不限 |

调整后重启 OpenVOS 生效。增加连接数时，按 OpenVOS 进程数计算总上限，并在 MariaDB 的 `max_connections` 中给 OpenSIPS 和维护连接留出余量。

## 登录与访问控制

- 初始账号 `admin`，初始密码 `openvos`。首次网页登录后只允许查询会话、修改初始密码和退出，改密成功后才能进入管理端。新密码至少 8 个字符，最多 72 字节。数据库只保存带随机盐的 bcrypt 哈希，成本参数为 12。该策略用于管理账号。SIP 话机按 OpenSIPS Digest 协议保存 SHA-512-256、SHA-256 和 MD5 摘要。
- 五位图片验证码带扭曲、干扰线和噪点，可点击刷新。验证码绑定 IP，两分钟有效，一次提交后作废。只有验证码通过后才统计账号或密码错误，成功登录清零。连续 5 次失败立即撤销该 IP 的会话并封禁登录 24 小时，期间请求不延长截止时间。截止后自动放行。
- 每个 IP 在滚动一分钟内最多提交 10 次登录或改密请求，二者合计同时只允许 1 次。验证码每个 IP 每分钟最多获取 20 次。上述操作全局最多并行 4 次。超限返回 HTTP 429。
- 会话绑定来源 IP，使用 HttpOnly、SameSite=Strict 的 Cookie。首次改密会话有效 10 分钟，改密成功后换发 8 小时会话。退出或服务重启后会话失效，封禁记录保留。
- 默认以直连地址识别 IP。反向代理须传递客户端地址，管理端才可用该地址绑定会话、限制登录及记录审计日志。

### 反向代理的客户端 IP

同机 Nginx 通过 `127.0.0.1:8080` 反向代理时，在现有 `openvos.toml` 的 `[admin]` 中填写以下选项，保存后重启 OpenVOS。其他代理填入 OpenVOS 实际看到的代理 IP，通过 IPv6 回环连接时填 `::1`。

```toml
listen_host = "127.0.0.1"
trusted_proxies = ["127.0.0.1"]
proxy_ip_header = "X-Forwarded-For"
```

在 Nginx 转发管理端的 `location` 中设置 `proxy_set_header X-Forwarded-For $remote_addr;`，让直接面向客户端的代理覆盖传入的同名头。如果代理写入的是 `X-Real-IP`，将 `proxy_ip_header` 改为 `"X-Real-IP"`，由代理覆盖对应头。用 HTTPS 反代时同时设置 `secure_cookie = true`，并限制转发范围，排除 `/internal/`。未转发客户端地址的隧道只能记录直连地址。配置生效后重新登录，即可在新日志中核对来源 IP。

### 重置管理员密码

在已初始化的部署目录中，从交互式终端运行以下命令。程序使用 `openvos.toml` 中的数据库连接配置，可以通过 `--config` 指定其他文件。

```sh
./openvos --reset_passwd
```

输入两次新密码，终端隐藏输入。新密码至少 8 个字符且最多 72 字节。重置成功后，原有管理员会话失效，网页可直接用新密码登录。管理端可以在重置期间继续运行。

## 接口与代码位置

| 路径 | 行为 |
| --- | --- |
| `GET /api/auth/captcha` | 获取一次性题目标识与验证码图片 |
| `POST /api/auth/login` | 提交 `username`、`password`、`challenge` 和 `answer`，返回 `mustChange` |
| `GET /api/auth/session` | 查询当前登录及强制改密状态 |
| `POST /api/auth/password` | 受限会话设置新密码并换发会话 |
| `POST /api/auth/logout` | 撤销会话并清除 Cookie |
| `POST /api/auth/password` | 首次登录设置新密码。日常改密须同时提交 `currentPassword` 和 `password`，成功后获得新会话 |
| `GET /api/access` | 在一个事务内读取账户、话机及在线标记、中继、两类路由、费率组和费率。当前为小站点全量读取，浏览器分页 |
| `GET /api/extensions/online` | 返回具有未过期注册记录的话机 ID 列表，ID 为字符串 |
| `POST /api/{resource}` | 新增配置，资源名为 `accounts`、`extensions`、`trunks`、`inbound`、`outbound`、`rateGroups` 或 `rates` |
| `PUT /api/accounts/{id}` | 编辑账户名称、付费模式，以及可留空的公司、邮箱和手机。账户编码和余额用于既有路由与账务关联 |
| `GET /api/system/status`、`GET /api/calls/live` | 查询服务状态和实时对话。后者支持 `page` 和 `size`，旧 `offset` 参数仍可独立使用 |
| `GET /api/system/sngrep`、`PUT /api/system/sngrep` | 查询启用、可用和占用状态，或提交布尔字段 `enabled` 更新运行期开关 |
| `GET /api/system/sngrep/{kind}/{id}` | 同源 WebSocket，使用 `openvos.sngrep.v1` 子协议。`kind` 为 `carrier`、`customer` 或 `extension`，`id` 为已存在的对象编号 |
| `GET /api/system/logs` | 查询操作日志，支持 `resource`、`action`、`result`、`ip` 筛选和 `page`、`size` 分页，旧 `before` 游标仍可单独使用 |
| `GET /api/system/notifications`、`PUT /api/system/smtp`、`POST /api/system/smtp/test`、`PUT /api/system/wecom` | 查询通知状态、保存 SMTP 或企业微信机器人配置，或使用已保存的 SMTP 发测试邮件 |
| `PUT /api/accounts/{id}/credit-limit` | 传入元的十进制字符串 `creditLimit`，更新账户欠费额度 |
| `PUT /api/rateGroups/{id}`、`PUT /api/rates/{id}` | 修改费率组或费率。金额通过十进制字符串传递，数据库使用整数微元 |
| `PUT /api/rate-bindings/{id}` | `target` 为 `account`、`customer` 或 `carrier`。传入 `groupId` 绑定，或传入 `clear: true` 解除 |
| `POST /api/quote` | 按 `accountId`、可选 `customerId`、`carrierId`、`caller`、`called` 和 `durationMs` 试算，返回两侧匹配与毛利 |
| `GET /api/calls` | 默认查询北京时间今日。可选 `month=YYYY-MM`，或同时指定同月的 `startTime` 与 `endTime`（北京时间 `YYYY-MM-DDTHH:mm:ss`，含首尾秒）。筛选支持 `direction`、`accountId` 或 `carrierAccount`（可取 `unassigned`），以及 `caller`、`called`、`minSeconds`、`trunkIp`。`page` 从 1 开始并返回总条数和页数，旧 `before` 游标仍可单独使用。`size` 可设为 10、20、50、100，`summary=1` 汇总所有匹配记录 |
| `POST /api/calls/exports` | 接受相同的账期和筛选条件。请求体的 `format` 为 `csv` 或 `pdf`，可同时传入同月的 `startDate` 和 `endDate`（`YYYY-MM-DD`，含首尾）。成功返回 202 和任务 ID |
| `GET /api/calls/exports`、`GET /api/calls/exports/{id}/download` | 查询导出进度，或下载已生成的文件。下载支持 HTTP Range |
| `POST /api/recharges` | 传入 `accountId`、十进制字符串 `amount`、唯一单号 `reference` 和可选备注 `note`。成功返回 200，包含 `entry` 和是否重复提交的 `replayed` |
| `GET /api/recharges` | 通过 `accountId` 和完整单号 `reference` 筛选，支持 `page`、`size` 分页，旧 `before` 游标仍可单独使用 |
| `PUT /api/extensions/{id}` | 编辑话机归属、号码、域名、密码和启停状态，更新摘要时不回读原密码 |
| `PUT /api/trunks/{id}` | 更新已有中继，保留中继 ID。编码或来话来源冲突，以及被路由引用时修改角色或所属账户，返回 409 |
| `POST /api/carrierAccounts`、`PUT /api/carrierAccounts/{id}` | 新增或编辑运营商结算账户。同一运营商的结算账号唯一，默认费率组只接受成本组 |
| `PUT /api/trunks/{id}/carrier-account` | 将运营商中继绑定到 `carrierAccountId`，或传入 `clear: true` 解除 |
| `PUT /api/inbound/{id}` | 更新呼入规则，话机和客户中继目标二选一。同来源运营商的 DID 冲突返回 409 |
| `PUT /api/outbound/{id}` | 更新呼出规则，同账户的前缀和优先级组合冲突返回 409。两类路由均提交完整配置，ID 不存在返回 404 |
| `GET /api/trunks/options` | 按运营商中继 ID 返回近期入站应答和主动探测结果 |
| `PATCH /api/{resource}/{id}` | 设置 `enabled`。中继单独设置 `allowReceive` 或 `allowSend` |
| `POST /api/preview` | 输入账户与被叫，如 `{"accountId":"1","number":"010123"}`，返回出口编码、前缀和优先级。没有可用规则返回 404 |
| `GET /internal/register/{domain}/{number}` | 只接受同机 OpenSIPS 的回环直连，独立于管理员认证。启用返回 200 和 `ok`，停用、未知或非本机请求返回 403，数据库失败返回 503 |
| `GET /internal/trunks/source/{proto}/{ip}/{port}` | 同机 OpenSIPS 用实际来源地址查运营商。匹配且至少启用一个方向时返回 204 |
| `GET /internal/trunks/probes` | 同机 OpenSIPS 查询允许送话的运营商 SIP 探测目标 |
| `POST /internal/trunks/inbound/{proto}/{ip}/{port}/{did}` | 同机 OpenSIPS 以两行纯文本提交 Call-ID 和主叫号码，查询可用目标并记录命中的呼入请求。兼容旧版只查询的 GET |
| `POST /internal/trunks/outbound/phone/{domain}/{number}/{called}` | 分机 INVITE 通过代理鉴权后由同机 OpenSIPS 提交 Call-ID，选择该账户的运营商出口并写入呼出记录 |
| `POST /internal/trunks/calls/{id}/{event}` | 新版呼入、呼出路由加 `?limits=1`，响应依次为目标类型、URI、话单 ID、运营商标识及上限、话机或客户中继标识及上限，用竖线分隔。话单 ID 为 0 时跳过事件上报。旧版呼入仍支持 `?events=1`。事件取 INVITE 最终状态码、`cancelled`、`caller` 或 `callee`，正文为原 Call-ID |
| `POST /internal/trunks/options/inbound/{proto}/{ip}/{port}`、`POST /internal/trunks/options/outbound/{state}` | 同机 OpenSIPS 上报入站应答及主动探测结果 |

管理端写请求使用 JSON，携带 `X-OpenVOS: 1` 请求头。ID、话机号码、DID 和前缀均用字符串，端口和优先级用整数。创建成功返回 201，状态更新成功返回 204。表单错误返回 400，唯一键冲突返回 409。

前端 `src/app` 组织页面，`src/components` 分离导航、汇总、列表和表单，`src/lib/access.ts` 定义接口类型。后端 `cmd/openvos` 管理启动和退出，`internal/config` 管理配置、日志和连接，`api` 处理 HTTP，`account` 和 `telephony` 处理业务约束，`opensips` 对接原生订户和注册授权。

## 隔离测试

在 Linux amd64 或 WSL 的仓库根目录运行。需要 Docker 和上述带 `web` 标签的 Linux amd64 程序。已具备 `openvos-db:trixie` 镜像时可跳过前两条构建命令。

```sh
bash dev/test.sh build
docker build -f dev/db.Dockerfile -t openvos-db:trixie dev
(cd backend && go test -c -o ../.local/management.test ./internal/api)
bash dev/test-management.sh backend/openvos .local/management.test
bash dev/test.sh smoke
```

[测试脚本](../dev/test-management.sh)使用无外网、无端口映射的临时容器，数据库位于 tmpfs。它通过 [OpenSIPS 入口](../opensips/opensips.cfg)加载各配置片段，启动 UDP 5060 并向本机 8080 查询注册权限。

### 2026-12-19 验收记录

- Debian 13 隔离环境使用 OpenSIPS 4.0.3、MariaDB 11.8.9 和 RTPengine 12.5.1.31-1+deb13u1。4 个 UDP 工作进程下，4 路同时呼入上限为 1 的客户中继，仅 1 路转发。运营商与话机的呼入、呼出共享上限，超限收到 `480 over limit` 和对应的 `Reason` 头，未扣费。两路并行振铃时 MI 返回 2 路早期对话，INVITE 重传未新增话单。挂断、取消、忙线与本地 488 后可再次呼叫。旧库补列后默认不限，重启保留三类上限。
- OpenSIPS 4.0.3 与 MariaDB 11.8.9 隔离验证了费率组、两侧独立取整、主被叫前缀优先顺序、客户中继覆盖与恢复继承。主叫挂断、被叫挂断、取消、忙线和分机离线共记录五条请求，重复应答和迟到事件没有覆盖结果。
- 四次相同单号并发提交只入账一笔 12.000001 元，另四个单号并发各入账 0.01 元。重启后保留五笔流水、12.040001 元余额、费率、账户绑定及呼叫记录。

- MariaDB 11.8.9 验证 GORM 创建管理员表、给旧版 IP 表补列并保留记录、重复启动保留新密码及封禁。测试程序在内存中生成一次性题目，验证首登限制、改密换发、退出和第五次失败封禁。24 小时到期边界用单元测试模拟时间验证。

- Debian 13 隔离环境，OpenSIPS 4.0.3 通过 `opensips -C`。单个 Go 程序可返回首页和 `/_next/static/` 脚本。管理 API 验证了未登录拒绝、重复账户冲突、已有原生订户导致的事务回滚、DID 前导零、呼出最长前缀与优先级、送话关闭与账户停用。
- SHA-256 Digest 注册与注销均收到 401 挑战后返回 200。编辑话机域名和密码后，旧密码重试返回 401，新密码注册并更新在线状态。账户停用、话机停用分别在挑战后收到 403。
- 独立复测默认回环入口，RTPengine 12.5.1.31-1+deb13u1 用户态双向媒体、BYE、CANCEL 通过。MI `core:version` 返回 4.0.3，`core:which` 返回 71 项，错误脚本重载返回 500 后仍能收到原有的 200 LabV2。
- 浏览器用测试数据检查新增、启停、匹配预览和手机布局。尚未验收真实运营商呼叫、路由发布、计费并发、内核转发或生产访问控制。
