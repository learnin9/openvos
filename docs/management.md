# OpenVOS 系统管理端开发与注册联调

[返回 README](../README.md) · [数据库初始化](./database.md) · [信令配置与发布](./opensips-configuration.md)

## 首批功能

对照 [VOS3000 操作指南](./VOS3000_Chinese_Manual_2.1.9.07_%28VOS3000.Com%29-vos300021907.pdf)的业务场景和[首版技术评估](./technical-assessment.md)，以下页码为手册印刷页码。

| 手册范围 | 当前操作 | 生效范围 |
| --- | --- | --- |
| 普通账户，第 14–15、24 页 | 创建唯一编码的账户，设置付费模式、销售费率组、启停状态，查看余额和名下接入数量 | 停用后拒绝新注册，呼出预览排除该账户。可人工充值，尚未启用通话扣费 |
| 话机与在线话机，第 80–81、95 页 | 新增和编辑号码、域名、密码、账户归属和启停，查看注册状态 | 变更原生订户时与业务记录在同一事务更新，冲突整体回滚。数据库注册入口在 Digest 通过后查启用状态 |
| 落地、对接网关，第 29–30、52 页 | 配置运营商或客户中继的对端 IP、端口、协议及允许方向。可在高级设置中单独指定来话来源 | OpenSIPS 读取运营商中继配置，进行 OPTIONS 探测及呼入来源匹配 |
| 话务批发，第 230–233 页 | 呼入以来源运营商和完整 DID 绑定同一账户的话机或客户中继。呼出按账户匹配最长前缀，再按优先级降序选出口 | OpenSIPS 实时读取路由，运营商来话按 DID 转发，注册话机在 INVITE 鉴权后向运营商送话 |

各列表支持搜索、状态筛选、分页、新增和启停。话机行的「编辑」可更新原记录。只改归属或启停时密码可留空，改号码或域名时须提供注册密码。停用话机或账户不会清除已有 Contact。在线状态表示 `opensips.location` 存在未过期的记录。话机管理页可见时每秒自动读取在线状态，切回页面时立即读取。默认安装的回环入口使用内存位置表。

新增或编辑话机时，可用「随机复杂密码」生成新密码，在保存前用「复制」录入话机。编辑表单的密码字段默认留空，已保存的注册密码无法查看或复制。

中继行的「编辑」可修改原记录的编码、地址、协议、方向权限、角色和所属账户。修改地址后，运营商来话来源匹配立即读取新配置，主动探测在下一轮使用新对端。中继被路由引用时，需先调整相关路由才能改变角色或所属账户。

呼入、呼出路由列表均可在「操作」列点击「编辑」，保存后保留路由 ID。呼入可修改所属账户、来源运营商、完整 DID、目标类型、呼入目标和启停状态。切换账户或目标类型后要重新选择目标，下一次来话按新配置匹配。呼出可修改所属账户、出口运营商、号码前缀、优先级和启停状态，保存后可通过「匹配预览」验证。新发起的分机呼叫使用更新后的规则。

中继列表的「OPTIONS 状态」每秒自动刷新。最近两分钟内，主动探测收到对端 `200 OK` 且本节点应答过对端的 OPTIONS 时，显示「双向正常」。若最新主动探测失败，则显示「主动探测失败」。结果保存在管理进程内存中，重启后重新采集。

## 计费管理

**呼入免费，只有呼出参与费率试算。** 当前版本不对呼入计提运营商成本。分机呼出已接入，实际扣费与财务结算尚未接入。

### 费率设置

1. 在「计费管理 → 费率设置」分别新增「客户销售」和「运营商落地」两类费率组。组的类型固定，可编辑名称和启停状态。
2. 选中费率组，点击「新增费率」。按每段填写秒数和费用，金额单位为元，最多 6 位小数。主被叫前缀均可留空，表示不限。仅匹配启用的条目，先取最长被叫前缀，同长度再取最长主叫前缀。同组内的前缀组合不可重复。主叫前缀只参与定价，不决定账户归属。
3. 点击「绑定费率」，给客户账户绑定销售价，给运营商中继绑定成本价。话机和客户中继默认使用账户销售价。客户中继可单独指定销售组，解除后恢复继承。也可在账户或中继行点击「费率」。中继更换角色或所属账户后会解除原有直接绑定。
4. 「呼出试算」手动指定账户、呼出来源、落地中继、号码及接通秒数，不检查实际路由与在线状态。主叫留空只匹配不限主叫的条目。任一侧组缺失、停用或无匹配均提示错误。客户中继指定组不可用时不会退回账户价。零价要明确填 0。

例：客户每 6 秒收 0.012 元，运营商每 60 秒收 0.05 元，双方均将首段、续段设成各自相同的时长和价格。通话 61 秒时，客户计 66 秒，应收 0.132 元，运营商计 120 秒，成本 0.100 元，毛利 0.032 元。时长为 0 表示未接通，双方均为零。

### 人工充值与流水

新账户及原先没有余额字段的账户初始余额为 0 元。预付费、后付费账户均可入账，停用不影响财务入账。余额不会改变接入状态。当前只能增加余额，未接入在线支付、退款、冲正或通话扣费。

1. 线下收款后，在「账户管理」对应行点「充值」，或在「计费管理 → 充值流水」点击「人工充值」并选定账户。
2. 单笔金额大于 0 且小于 100 万元，最多 6 位小数。单号由页面生成，也可改填唯一的收款凭证号，限 64 位字母、数字、点、横线和下划线。备注可留空。核对账户、金额与单号后点击「确认入账」。
3. 在「充值流水」按账户和完整单号查询操作员、入账时间、金额及变动前后余额。**提交后未收到回执，先按原单号查账。** 同一单号、账户、金额、备注重试返回原回执，换单号会按另一笔充值处理。单号已占用但内容不同返回冲突。

### 呼叫记录

「呼叫记录」按呼入、呼出筛选，每页 20 条。第一页可见时每 3 秒刷新，翻页查看历史时暂停。运营商呼入或注册话机呼出的初始 INVITE 命中有效路由后写入一行。未命中路由、路由预览和费率试算均不生成记录。

点击「详情」可见账户、中继、目标、Call-ID、INVITE 响应、接听及结束时间。OpenSIPS 通过同机回环异步上报事件，Go 以记录 ID 和 Call-ID 关联。成功应答写接听时间，BYE 写结束时间及挂断方，取消、忙线、分机离线等保留失败结果。列表按管理端收到事件的时间估算时长。历史请求不会补造缺失事件。若只看到「已收到请求」或「已接听」，可核对节点路由版本、Go 日志和对应 Call-ID 的应答、BYE。事件可能迟到或丢失，这些时间不用于结算。

升级时先运行新版 `openvos`，由 GORM 自动补齐业务库。费率、余额、充值只需要管理端更新。采集完整呼入事件还需更新 [routes/inbound.cfg](../opensips/routes/inbound.cfg)，两处回环 URL 均需保留节点实际管理端口，按[部署说明](./debian13.md#运营商呼入联调)检查并加载。旧版 GET 只查询路由，未带 `events=1` 的 POST 只记录请求。需要回退时先恢复旧路由，检查并加载后再回退管理端，保留新增的业务表和字段。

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

话机接入前先[启用数据库话机注册](./debian13.md#启用数据库话机注册)。OpenSIPS 通过回环地址访问管理端的注册授权接口，端口应与管理端配置一致。

分开开发时，在 `backend/` 执行 `go run ./cmd/openvos -config openvos.toml`，不带 `web` 标签只提供接口。在 `frontend/` 执行 `pnpm run dev`，访问 <http://127.0.0.1:3000/>，开发服务器将 `/api/` 转发至本机 8080。静态发布时在干净的工作区构建，`pnpm run build` 自动复制 `out/` 至 Go 的嵌入目录，之后重新编译 Go。目标机无需 Node.js。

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
- 默认以直连地址识别 IP。SSH 隧道、同机代理或开发服务器可能共用回环 IP，封禁会影响共用该地址的所有人。使用 HTTPS 反代时设置 `secure_cookie = true`，只在代理明确重写 `X-Forwarded-For` 且不允许绕过代理时配置 `trusted_proxies`。限制转发范围，不转发 `/internal/`。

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
| `GET /api/access` | 在一个事务内读取账户、话机及在线标记、中继、两类路由、费率组和费率。当前为小站点全量读取，浏览器分页 |
| `GET /api/extensions/online` | 返回具有未过期注册记录的话机 ID 列表，ID 为字符串 |
| `POST /api/{resource}` | 新增配置，资源名为 `accounts`、`extensions`、`trunks`、`inbound`、`outbound`、`rateGroups` 或 `rates` |
| `PUT /api/rateGroups/{id}`、`PUT /api/rates/{id}` | 修改费率组或费率。金额通过十进制字符串传递，数据库使用整数微元 |
| `PUT /api/rate-bindings/{id}` | `target` 为 `account`、`customer` 或 `carrier`。传入 `groupId` 绑定，或传入 `clear: true` 解除 |
| `POST /api/quote` | 按 `accountId`、可选 `customerId`、`carrierId`、`caller`、`called` 和 `durationMs` 试算，返回两侧匹配与毛利 |
| `GET /api/calls` | 可选方向 `direction=inbound` 或 `outbound`，通过 `before` 传入上一页末行 ID |
| `POST /api/recharges` | 传入 `accountId`、十进制字符串 `amount`、唯一单号 `reference` 和可选备注 `note`。成功返回 200，包含 `entry` 和是否重复提交的 `replayed` |
| `GET /api/recharges` | 通过 `accountId` 和完整单号 `reference` 筛选，`before` 传入上一页末行 ID |
| `PUT /api/extensions/{id}` | 编辑话机归属、号码、域名、密码和启停状态，更新摘要时不回读原密码 |
| `PUT /api/trunks/{id}` | 更新已有中继，保留中继 ID。编码或来话来源冲突，以及被路由引用时修改角色或所属账户，返回 409 |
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
| `POST /internal/trunks/calls/{id}/{event}` | 路由请求加 `?events=1` 时，写入成功后响应末尾附加记录 ID。事件取 INVITE 最终状态码、`cancelled`、`caller` 或 `callee`，正文为原 Call-ID |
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

- OpenSIPS 4.0.3 与 MariaDB 11.8.9 隔离验证了费率组、两侧独立取整、主被叫前缀优先顺序、客户中继覆盖与恢复继承。主叫挂断、被叫挂断、取消、忙线和分机离线共记录五条请求，重复应答和迟到事件没有覆盖结果。
- 四次相同单号并发提交只入账一笔 12.000001 元，另四个单号并发各入账 0.01 元。重启后保留五笔流水、12.040001 元余额、费率、账户绑定及呼叫记录。

- MariaDB 11.8.9 验证 GORM 创建管理员表、给旧版 IP 表补列并保留记录、重复启动保留新密码及封禁。测试程序在内存中生成一次性题目，验证首登限制、改密换发、退出和第五次失败封禁。24 小时到期边界用单元测试模拟时间验证。

- Debian 13 隔离环境，OpenSIPS 4.0.3 通过 `opensips -C`。单个 Go 程序可返回首页和 `/_next/static/` 脚本。管理 API 验证了未登录拒绝、重复账户冲突、已有原生订户导致的事务回滚、DID 前导零、呼出最长前缀与优先级、送话关闭与账户停用。
- SHA-256 Digest 注册与注销均收到 401 挑战后返回 200。编辑话机域名和密码后，旧密码重试返回 401，新密码注册并更新在线状态。账户停用、话机停用分别在挑战后收到 403。
- 独立复测默认回环入口，RTPengine 12.5.1.31-1+deb13u1 用户态双向媒体、BYE、CANCEL 通过。MI `core:version` 返回 4.0.3，`core:which` 返回 71 项，错误脚本重载返回 500 后仍能收到原有的 200 LabV2。
- 浏览器用测试数据检查新增、启停、匹配预览和手机布局。尚未验收真实运营商呼叫、路由发布、计费并发、内核转发或生产访问控制。
