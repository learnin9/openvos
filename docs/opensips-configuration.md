# OpenSIPS 配置管理与 WSL2 演练

2026-12-18 · [返回首版技术评估](./technical-assessment.md)

**日常运营通过后台改数据，变更 SIP 处理流程才发布脚本。** OpenVOS 使用 OpenSIPS 4.x。第 1 至 3 节以 4.0.x 稳定版为基线，第 4 节保留旧版演练记录，第 5 节列出 4.x 验收步骤。

## 推荐部署环境

**优先在 Debian 12（Bookworm）或 Debian 13（Trixie）上部署 OpenSIPS 4.x 和 RTPengine MR26。** 两个发行版的默认仓库分别提供 RTPengine 10.5 和 12.5 系列。安装前在目标节点检查系统和候选包版本。

```sh
cat /etc/os-release
apt-cache policy rtpengine-daemon
```

若候选版本不属于 MR26，选择适配该 Debian 发行版的 MR26 软件包，或基于 SIPwise 的 `mr26.*` 标签在目标发行版上构建。安装后运行 `rtpengine --version`，记录完整版本和来源。若启用内核转发，还需核对运行内核与 RTPengine 内核模块的兼容性。

## 1. 配置文件边界

建议正式部署使用固定入口 `/etc/opensips/opensips.cfg`。入口本身只按顺序包含片段，便于审查运行中的版本。以下是建议布局，尚未部署到系统目录。

```text
opensips.cfg
node.cfg                 本机监听地址、对外通告地址、进程数与日志级别
modules.cfg              加载模块、模块参数、私有管理接口
routes/
  main.cfg               请求入口、事务去重、CANCEL 与会话内请求分流
  access.cfg             REGISTER、话机鉴权、固定 IP 中继身份识别
  routing.cfg            来话 DID 查找、去话路由组和前缀选择、号码改写
  billing.cfg            授权、应答、续额到期、通话结束与计费事件
  relay.cfg              转发、应答、失败处理与 RTPengine 资源释放
```

```opensips
include_file "node.cfg"
include_file "modules.cfg"
include_file "routes/main.cfg"
include_file "routes/access.cfg"
include_file "routes/routing.cfg"
include_file "routes/billing.cfg"
include_file "routes/relay.cfg"
```

仅 `main.cfg` 定义主 `route {}`。其余文件使用命名路由及对应的应答、失败或会话回调。必需片段用 `include_file`，缺失时阻止发布。环境模板与公共脚本纳入版本管理，部署时生成节点参数和含数据库连接信息的私有片段，真实凭据不入库、不进前端和发布日志。

**处理顺序**：先处理 SIP 事务重传、取消和已有会话。REGISTER 单独鉴权。仅初始 INVITE 进入来源识别、路由选择和计费授权。选定的账户、计费号码、费率版本、会话 ID 和已授权截止时间随会话保存。更改路由只影响新呼叫，已有呼叫的 BYE 仍要能正确转发并触发结算。

## 2. Go 后台和 MariaDB 的职责

建议同一 MariaDB 实例分为 `opensips` 和 `openvos` 两个逻辑库。下表为候选表名及职责，尚未创建数据库。原生表使用对应版本的 OpenSIPS 建表脚本，GORM 只迁移项目自有表。

| 业务 | Go 管理的业务数据 | OpenSIPS 使用的数据 |
| --- | --- | --- |
| 话机 | `extensions` 保存所属账户、号码和启停状态 | `subscriber` 用于认证，`location` 由注册模块维护，是否持久化取决于运行模式 |
| 双向中继 | `trunks` 定义客户或运营商角色、接收来源、送话地址和方向权限 | `address` 用于来源识别，`dr_gateways` 用于选择送话目标 |
| 呼入 | `inbound_routes` 保存来源中继、完整 DID 和目标 | 目标为话机时查当前 Contact，目标为 PBX 时取指定客户网关 |
| 呼出 | Go 校验账户路由组、前缀和优先级，禁止同组同前缀同优先级冲突 | `dr_rules` 关联出口网关，按组与最长前缀选择 |
| 计费 | `accounts`、`rate_groups`、`rates`、`billing_sessions`、`transactions`、`cdr` 管理额度、费率版本、冻结、流水和已结话单 | `dialog` 模块跟踪会话，`acc` 记录原始话单，按平台会话 ID 关联结算 |

管理页面只调用 Gin API。Go 负责校验、写库、调用 OpenSIPS 管理接口（MI）并核验结果。一个配置项只设一个写入入口。例如，后台保存中继后生成原生地址和网关记录，不再提供第二套可独立修改这些记录的表单。Go 不直接写在线注册位置或运行中的对话。

**保存和生效分开记录。** 数据库提交后显示“待生效”，对应的 MI 调用和核验均成功后显示“已生效”。出现超时先查询实际状态，避免把响应丢失误判为配置未执行。

## 3. 配置发布与回退

| 操作 | 数据来源与生效方式 | 核验方法 |
| --- | --- | --- |
| 新增或调整固定 IP 中继来源 | Go 更新 `address`，调用 `permissions:address_reload` | 核对 `permissions:address_dump` 与来源匹配 |
| 更改呼出前缀、优先级或网关目标 | Go 更新 `dr_rules`、`dr_gateways`，调用 `drouting:reload` | 用 `drouting:number_routing` 核对路由组、前缀和候选网关 |
| 修改呼入 DID 指向 | 按来源中继和完整号码查业务表，首版建议按次查询 | 新来话命中预期 PBX 或注册目标 |
| 新增话机、禁用账户、修改费率 | 新鉴权或授权时读生效数据，Go 固化本次费率版本 | 验证新呼叫。停用话机还需拒绝向其发起的新呼入，旧 Contact 可能仍在 |
| 调整兼容的路由脚本 | 在相同二进制、模块和节点参数下先执行 `opensips -C -f "/path/to/opensips.cfg"`，通过后才尝试 MI 的 `core:reload_routes` | 核对新逻辑、正在进行的会话及日志。模块初始化约束可能导致拒绝重载 |
| 修改监听地址、模块加载、进程数、初始化参数 | 计划重启，先停止分配新呼叫、等待已有通话结束 | 重新检查监听、依赖、注册与呼叫。单节点存在维护窗口 |

例如把客户甲的 `010` 出口从运营商 A 切到 B，只更新该组动态路由并进行 `drouting:reload`。无需写配置文件或重启进程。若同时调整来源授权和出口，数据库事务与多条 MI 命令无法原子完成。建议先准备并核验新出口，最后放开来源权限。撤销时先禁用入口，再撤销出口。

**发布失败处理**：记录期望版本、每个模块的执行结果和最近成功版本。部分成功时先限制受影响的新呼叫，恢复上一版数据并重载已变更的模块，核验后再开放。脚本重载失败时也要恢复磁盘上的有效版本，避免下次重启加载坏文件。运行中的会话可能执行新版本回调，不能随意删除或改名已有回调。

单机部署建议 Go 经 `mi_datagram` 的 Unix socket 调用管理命令，限定服务身份和允许的命令。浏览器不接触 MI。异机部署再评估受保护的管理网络与 `mi_http`。

## 4. WSL2 演练记录

**历史记录，仅供对照。** 下表结果不计入 4.x 验收。2026-12-18 在 Windows 的 `Ubuntu-26.04` 发行版中运行，系统为 Ubuntu 26.04.1 LTS x86_64。使用 OpenSIPS 官方 Resolute 3.6 稳定仓库的 `3.6.10-1` 包，校验 InRelease 签名、索引及软件包 SHA-256 后在普通用户缓存目录解包。未全局安装、修改系统配置或连接生产线路。

| 演练 | 实际观察 |
| --- | --- |
| 拆分入口 | 入口通过相对路径包含 `node.cfg`、`modules.cfg`、`routes.cfg`，`opensips -C` 通过 |
| 内存注册 | 测试 OPTIONS 先返回 404，REGISTER 返回 200，之后 OPTIONS 查到 Contact，注销后重新返回 404 |
| 模拟来电 | 回环地址的模拟 PBX 呼叫已注册话机，完成 INVITE、200、ACK。MI 查到已确认对话 |
| 在线修改 | 通话期间只修改 OPTIONS 应答标记，`reload_routes` 返回 OK，后续探测从 LabV1 变为 LabV2，对话 ID 保持不变 |
| 错误配置 | 实验中故意提交语法错误，静态检查失败，MI 重载也返回 500。原 LabV2 继续响应，随后还原文件 |
| 结束通话 | 原对话的 BYE 获得 200，对话从状态 4 变为 5。测试进程正常退出 |

当时只使用本机测试端点和内存位置表，未覆盖 Digest 认证、SDP、RTP 或计费。原脚本仅存于旧环境缓存。

## 5. 后续演练与验收

优先在 Debian 12 或 Debian 13 上联调，按发行版分别记录结果。已在 [Debian 13 容器内完成 4.0.3 回环测试](./source-lab.md)，覆盖下列基础信令和用户态媒体，注册使用内存表。独立测试库、两个模拟运营商 A、B 和完整业务验收仍待进行。均使用隔离测试地址，不接实际运营商。

### OpenSIPS 4.x 基础验收

1. 运行 `opensips -V`，记录 4.0.x 的具体版本。准备同版本模块、配置模板和官方建表脚本，使用独立测试库。
2. 用实际入口路径执行 `opensips -C -f "/path/to/opensips.cfg"`。检查通过后启动测试节点，通过 MI 的 `core:version` 和 `core:which` 核对运行版本及已加载的命令。
3. 验证注册、Contact 查询及注销。保持模拟通话，更新 OPTIONS 应答标记，检查通过后调用 `core:reload_routes`，确认新请求返回新标记且原对话 ID 不变。
4. 在隔离环境验证错误脚本被拒绝，确认上一版仍响应，原通话的 BYE 收到 200。还原有效脚本后再开展业务验证。

### 业务验收

| 顺序 | 演练 | 通过条件 |
| --- | --- | --- |
| 1 | MariaDB 与 Digest 认证 | 正确凭据可注册和发起新呼叫，错误凭据、禁用话机与失效注册均按策略拒绝 |
| 2 | 双向固定 IP 中继和动态路由 | 客户 PBX、话机均可呼出，运营商可按 DID 分别呼入两类目标。未知来源和未匹配 DID 不得转入出局路由 |
| 3 | RTPengine MR26 及跨网络媒体 | 确认媒体经中继双向通音，取消、正常挂断和强拆均释放媒体。记录 Debian 版本、内核版本、转发模式和实际通告地址 |
| 4 | CDR 与后付费 | 未接通不收费，计费边界正确，重复事件只产生一笔应收 |
| 5 | 预付费与异常恢复 | 共享账户并发时冻结总额不超过余额，续额失败后按已授权期限结束，核对 BYE、最后一个 RTP 包和结算金额 |

### 路由切换用例

1. 为客户甲配置 `010` 走 A、`0` 走 B。拨打 `010` 开头的测试号码，记录第一通呼叫的 Call-ID、对话 ID 和实际出口，保持接通。
2. 仅把 `010` 的出口改为 B，提交后执行 `drouting:reload`，通过 `drouting:number_routing` 核验候选网关。
3. 使用相同账户再次呼叫同一号码，确认第二通 INVITE 到达 B。挂断第一通，确认 BYE 仍送达 A 且收到 200。核对两通呼叫使用不同的会话 ID。
4. 在隔离环境模拟发布失败，检查后台不会显示“已生效”。恢复旧配置并重新核验，确认下一通呼叫回到 A。

记录每次发布的版本、相关 MI 返回值、模拟端实际收发的 SIP 消息和最终结果。仅有数据库更新成功或 MI 返回 OK，仍不足以证明呼叫已切换。

## 6. 参考资料

- [OpenSIPS 4.0 路由重载限制](https://docs.opensips.org/manual/4-0/interface-coremi/)与 [Unix socket 管理接口](https://docs.opensips.org/manual/4-0/modules/mi_datagram/)。
- [来源授权与地址重载](https://docs.opensips.org/manual/4-0/modules/permissions/)、[动态路由与网关查询](https://docs.opensips.org/manual/4-0/modules/drouting/)、[会话跟踪](https://docs.opensips.org/manual/4-0/modules/dialog/)。
- [OpenSIPS 4.0 官方软件包](https://apt.opensips.org/packages.html?v=4.0)。
- [SIPwise RTPengine 版本标签](https://github.com/sipwise/rtpengine/tags)及 Debian 的 [Bookworm 软件包](https://packages.debian.org/bookworm/rtpengine-daemon)和 [Trixie 软件包](https://packages.debian.org/trixie/rtpengine-daemon)。
