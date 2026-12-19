# OpenVOS 系统管理端开发与注册联调

[返回 README](../README.md) · [数据库初始化](./database.md) · [信令配置与发布](./opensips-configuration.md)

## 首批功能

对照 [VOS3000 操作指南](./VOS3000_Chinese_Manual_2.1.9.07_%28VOS3000.Com%29-vos300021907.pdf)的业务场景和[首版技术评估](./technical-assessment.md)，本阶段使用已有的五张业务表。以下页码为手册印刷页码。

| 手册范围 | 当前操作 | 生效范围 |
| --- | --- | --- |
| 普通账户，第 14–15、24 页 | 创建唯一编码的账户，设置付费模式、启停状态，查看名下话机和客户中继数量 | 停用后拒绝新注册，呼出预览排除该账户。尚无余额、费率和扣费 |
| 话机与在线话机，第 80–81、95 页 | 新增和编辑号码、域名、密码、账户归属和启停，查看注册状态 | 变更原生订户时与业务记录在同一事务更新，冲突整体回滚。数据库注册入口在 Digest 通过后查启用状态 |
| 落地、对接网关，第 29–30、52 页 | 配置运营商或客户中继的对端 IP、端口、协议及允许方向。可在高级设置中单独指定来话来源 | OpenSIPS 读取运营商中继配置，进行 OPTIONS 探测及呼入来源匹配 |
| 话务批发，第 230–233 页 | 呼入以来源运营商和完整 DID 绑定同一账户的话机或客户中继。呼出按账户匹配最长前缀，再按优先级降序选出口 | OpenSIPS 实时读取呼入规则并转发来话。呼出支持匹配预览 |

各列表支持搜索、状态筛选、分页、新增和启停。话机行的「编辑」可更新原记录。只改归属或启停时密码可留空，改号码或域名时须提供注册密码。停用话机或账户不会清除已有 Contact。在线状态表示 `opensips.location` 存在未过期的记录。话机管理页可见时每秒自动读取在线状态，切回页面时立即读取。默认安装的回环入口使用内存位置表。

新增或编辑话机时，可用「随机复杂密码」生成新密码，在保存前用「复制」录入话机。编辑表单的密码字段默认留空，已保存的注册密码无法查看或复制。

中继行的「编辑」可修改原记录的编码、地址、协议、方向权限、角色和所属账户。修改地址后，运营商来话来源匹配立即读取新配置，主动探测在下一轮使用新对端。中继被路由引用时，需先调整相关路由才能改变角色或所属账户。

中继列表的「OPTIONS 状态」每秒自动刷新。最近两分钟内，主动探测收到对端 `200 OK` 且本节点应答过对端的 OPTIONS 时，显示「双向正常」。若最新主动探测失败，则显示「主动探测失败」。结果保存在管理进程内存中，重启后重新采集。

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
| `GET /api/access` | 在一个事务内读取账户、话机及在线标记、中继和两类路由。当前为小站点全量读取，浏览器分页 |
| `GET /api/extensions/online` | 返回具有未过期注册记录的话机 ID 列表，ID 为字符串 |
| `POST /api/{resource}` | 新增配置，资源名为 `accounts`、`extensions`、`trunks`、`inbound` 或 `outbound` |
| `PUT /api/extensions/{id}` | 编辑话机归属、号码、域名、密码和启停状态，更新摘要时不回读原密码 |
| `PUT /api/trunks/{id}` | 更新已有中继，保留中继 ID。编码或来话来源冲突，以及被路由引用时修改角色或所属账户，返回 409 |
| `GET /api/trunks/options` | 按运营商中继 ID 返回近期入站应答和主动探测结果 |
| `PATCH /api/{resource}/{id}` | 设置 `enabled`。中继单独设置 `allowReceive` 或 `allowSend` |
| `POST /api/preview` | 输入账户与被叫，如 `{"accountId":"1","number":"010123"}`，返回出口编码、前缀和优先级。没有可用规则返回 404 |
| `GET /internal/register/{domain}/{number}` | 只接受同机 OpenSIPS 的回环直连，独立于管理员认证。启用返回 200 和 `ok`，停用、未知或非本机请求返回 403，数据库失败返回 503 |
| `GET /internal/trunks/source/{proto}/{ip}/{port}` | 同机 OpenSIPS 用实际来源地址查运营商。匹配且至少启用一个方向时返回 204 |
| `GET /internal/trunks/probes` | 同机 OpenSIPS 查询允许送话的运营商 SIP 探测目标 |
| `GET /internal/trunks/inbound/{proto}/{ip}/{port}/{did}` | 同机 OpenSIPS 查询已启用的运营商呼入规则和可用目标 |
| `POST /internal/trunks/options/inbound/{proto}/{ip}/{port}`、`POST /internal/trunks/options/outbound/{state}` | 同机 OpenSIPS 上报入站应答及主动探测结果 |

写请求使用 JSON，携带 `X-OpenVOS: 1` 请求头。ID、话机号码、DID 和前缀均用字符串，端口和优先级用整数。创建成功返回 201，状态更新成功返回 204。表单错误返回 400，唯一键冲突返回 409。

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

- MariaDB 11.8.9 验证 GORM 创建管理员表、给旧版 IP 表补列并保留记录、重复启动保留新密码及封禁。测试程序在内存中生成一次性题目，验证首登限制、改密换发、退出和第五次失败封禁。24 小时到期边界用单元测试模拟时间验证。

- Debian 13 隔离环境，OpenSIPS 4.0.3 通过 `opensips -C`。单个 Go 程序可返回首页和 `/_next/static/` 脚本。管理 API 验证了未登录拒绝、重复账户冲突、已有原生订户导致的事务回滚、DID 前导零、呼出最长前缀与优先级、送话关闭与账户停用。
- SHA-256 Digest 注册与注销均收到 401 挑战后返回 200。编辑话机域名和密码后，旧密码重试返回 401，新密码注册并更新在线状态。账户停用、话机停用分别在挑战后收到 403。
- 独立复测默认回环入口，RTPengine 12.5.1.31-1+deb13u1 用户态双向媒体、BYE、CANCEL 通过。MI `core:version` 返回 4.0.3，`core:which` 返回 71 项，错误脚本重载返回 500 后仍能收到原有的 200 LabV2。
- 浏览器用测试数据检查新增、启停、匹配预览和手机布局。尚未验收真实运营商呼叫、路由发布、计费并发、内核转发或生产访问控制。
