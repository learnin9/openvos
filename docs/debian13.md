# Debian 13 安装与配置

[返回 OpenVOS 系统](../README.md) · [下一步准备 MariaDB](./database.md) · [业务路由与验收](./opensips-configuration.md)

适用于 Debian 13（Trixie）amd64，OpenSIPS 和 RTPengine 部署在同一台主机。命令在仓库根目录用 root 执行。只想跑回环测试可直接看[第 5 节](#5-隔离回环测试)。已有机器找不到 `.ko`，先看[第 4 节](#4-排查内核转发)，无需先重装。

安装软件包可能自动启动服务，RTPengine 启用内核转发时还会管理 nftables 规则。已有业务节点应先排空通话、备份配置和防火墙规则，再安排变更。第 3 节和第 5 节的回环示例仅用于隔离联调。

## 自动安装基础服务

在运行 systemd 的 Debian 13 amd64 主机上使用 [install.sh](../install.sh)。脚本使用仓库内的配置、授权与业务 SQL，请保留完整目录。以下命令在仓库根目录以 root 执行。已用包管理器安装并启动 OpenSIPS、RTPengine 的服务器也用同一入口。

**新装默认内核模式前**，先执行 `apt update && apt upgrade`，确认内核升级完成后执行 `reboot`。重新登录，按[安装前检查](../README.md#安装前先升级并重启)确认已运行新内核且有匹配的头文件，再执行下列命令。脚本不会代为升级系统或重启。

```sh
bash install.sh --check
bash install.sh --install
```

不带参数等同于 `--check`，只查看环境、已有版本、项目文件及服务状态。安装模式会更新 APT 索引、补齐软件包、写入新装配置、启用服务和创建数据库。新装前先核对服务器用途。已有业务应先备份并安排维护窗口，APT 安装依赖时可能触发服务重启。

| 环节 | 行为 |
| --- | --- |
| OpenSIPS | 缺少官方源时配置 `trixie 4.0-releases`，首次下载密钥检查 SHA-256。已安装主程序时按其精确版本补齐认证、MySQL 驱动、原生 SQL 和 REST 模块。新装将 `opensips/` 中的业务配置和路由复制到 `/etc/opensips/`，从初始化凭据生成私有 `database.local.cfg`，校验后启动 |
| RTPengine | 新装默认安装当前内核头文件、DKMS、nftables 和 `rtpengine` 元包。启用严格内核模板，检查模块、表 0 与 nftables 规则。仅做用户态联调可改用 `bash install.sh --install --userspace`，只安装媒体守护进程和用户态模板 |
| OpenSIPS 日志 | 安装 rsyslog 和 logrotate，补齐 `/etc/rsyslog.d/30-openvos-opensips.conf` 和 `/etc/logrotate.d/openvos-opensips`。校验配置后启用并重启 rsyslog，启用并启动 `logrotate.timer`。重跑时保留同路径已有的规则 |
| 实时信令跟踪 | 安装 Debian 的 `sngrep` 和提供 `prlimit` 的 `util-linux`，检查 `/usr/bin/sngrep -V`。默认关闭，仅在管理员[打开信令终端](./management.md#实时信令跟踪)时启动 |
| 已有服务 | 已安装的 OpenSIPS 与 RTPengine 不写入项目模板，不主动切换媒体模式。缺少包但存在同名程序或配置目录时停止。不要用此脚本升级已有服务 |
| MariaDB | 使用 [database/init.sh](../database/init.sh) 的 `ensure` 模式。仅在目标库和账号都不存在时进入首次初始化。先用本机 Unix socket 维护账号改密，再以新密码通过 TCP 登录并导入 7 份原生 SQL 和 `001_access.sql`，生成本机应用账号并验证登录 |

**第 3 步需要交互式终端。** 首次初始化会用中文提示两次输入 MariaDB root 新密码。输入不回显，空密码或两次不一致时重新输入。确认后会替换已有的数据库 root 密码，请同步更新依赖旧密码的维护任务。详见[密码与登录验证](./database.md#密码与登录验证)。

**重复执行**时，脚本用 `/root/openvos-db.XXXXXXXX/001_access.ok` 识别已完成的部署，验证原账号登录、原生表和版本记录、业务表访问，并确保管理端有[业务库自动升级](./database.md#业务库自动升级)所需权限，跳过 SQL 导入。不要移动或公开这个私有目录。缺少完成标记、多个标记、账号冲突或部分导入时停止，保留现场，按[数据库指南](./database.md)核对。脚本不自动清库、补齐残缺表、轮换密码或回滚 APT 和 DDL。

安装脚本只将业务配置放到 `/etc/opensips/`。`lab/` 用于联调，`logging/` 下的规则安装到 rsyslog 和 logrotate 的配置目录。OpenSIPS 单元在 MariaDB 的启动步骤之后运行，并检查私有配置文件已生成。若新装在业务配置校验前中断，`.openvos-install-pending` 会阻止 OpenSIPS 提前启动，解决报错后重跑安装脚本可继续。

安装结束后检查 `systemctl status mariadb rtpengine-daemon opensips rsyslog.service logrotate.timer --no-pager`。接着[启动 OpenVOS 管理端](./management.md#使用-systemd-启动)，再创建账户、中继、话机及相关路由。已有节点按原配置工作。查看日志见[OpenSIPS 信令日志](#opensips-信令日志)，验证真实媒体是否进入内核见[第 4 节](#4-排查内核转发)。

内核转发验收通过后，建议[关闭内核自动升级](../README.md#安装后建议关闭内核自动升级)，在维护窗口手动安装内核安全补丁并复查 DKMS 构建结果。

### 安装验收记录

2026-12-18，在两台临时 Debian 13 amd64 虚拟机上分别验证默认内核模式和用户态模式。内核为 `6.12.122+deb13-cloud-amd64`，软件包为 OpenSIPS `4.0.3-1`、RTPengine `12.5.1.31-1+deb13u1`、MariaDB `1:11.8.9+ds-0+deb13u1`。

- 三个 systemd 服务均为 active，原生库 13 张表，业务库 5 张表。重复安装后主进程 PID、入口和模块配置、媒体配置及两个客户端凭据文件的校验值不变。
- 两种模式均验证回环注册、双向 PCMU、BYE、CANCEL 和注销。测试使用临时加长的媒体用例，保持安装后的路由配置不变。
- 默认安装成功加载 `xt_RTPENGINE`，nftables 检查通过。通话中间隔一秒两次读取 `/proc/rtpengine/0/list`，双向计数均从 154 增至 194 包，错误为 0。结束后列表为空。此结果不覆盖跨 NAT、并发容量或目标服务器的内核签名策略。

以下第 1 至 3 节为手动安装与配置参考。自动安装成功后无需再执行，尤其不要用回环模板替换已有节点配置。

## 启用数据库话机注册

使用新版安装脚本新装时，业务配置和 `database.local.cfg` 已就位。以下配置步骤适用于手动部署，或原本使用回环路由的旧节点。回环路由只接受固定来源与话机号码，普通话机连接时可能收到 `403 Forbidden`。

把仓库中 `opensips/` 下的注册配置按原目录结构更新到 `/etc/opensips/`。服务加载 `opensips.cfg`，由它包含以下片段。

| 文件 | 职责 |
| --- | --- |
| `node.cfg` | 监听所有 IPv4 网卡的 UDP 和 TCP 5060，通过 syslog 输出节点日志 |
| `database.local.cfg` | 本机私有数据库连接参数，由 `database.example.cfg` 创建 |
| `modules.cfg` | 集中加载模块，设置数据库鉴权和位置表持久化 |
| `routes/main.cfg` | 分发 REGISTER、OPTIONS、运营商呼入、话机和客户中继呼出 |
| `routes/registration.cfg` | 话机和动态中继的 Digest 鉴权、管理端授权、保存或注销注册 |
| `routes/trunk-options.cfg` | 读取固定来源和运营商 OPTIONS 探测目标，对动态中继按实际注册来源逐通鉴权 |
| `routes/inbound.cfg` | 查询运营商呼入规则，共用呼入呼出的 SIP 转发、媒体和记录处理 |
| `routes/outbound.cfg` | 对已注册分机的 INVITE 做代理鉴权，按账户选择落地中继 |

首次部署时，从仓库根目录创建私有参数文件。已有 `/etc/opensips/database.local.cfg` 时，直接编辑该文件。

```sh
sudo install -o root -g opensips -m 0640 opensips/database.example.cfg /etc/opensips/database.local.cfg
sudoedit /etc/opensips/database.local.cfg
```

将 `YOUR_DB_PASSWORD` 替换为初始化生成的私有 `opensips.cnf` 中的信令数据库密码。从旧配置升级时，也可以把现用的数据库连接串移到 `db_default_url`。OpenSIPS 启动时通过 `include_file` 读取该文件，`auth_db` 和 `usrloc` 共用该连接参数。

默认业务授权和探测配置地址为 `127.0.0.1:8080`。管理端使用其他端口时，同时调整 `routes/main.cfg`、`routes/registration.cfg`、`routes/trunk-options.cfg`、`routes/inbound.cfg` 和 `routes/outbound.cfg` 中的回环 URL。

首次部署业务配置时，先启动 OpenVOS 管理端并确认本机业务接口能访问，同时安装下文的日志规则。更新配置后先检查语法，再在维护窗口重启 OpenSIPS。

```sh
opensips -C -f "/etc/opensips/opensips.cfg"
```

话机的注册服务器填写 OpenSIPS 可达地址，端口为 5060。SIP 域名和号码使用后台的值，账户及话机都要启用。REGISTER 根据 Digest 和账户状态授权，话机可从任意来源 IP 注册。同一域下每个号码只保留一个 Contact。新客户端成功注册后替换原有 Contact，旧客户端继续自动注册时也可以再次接管。

对端使用动态地址时，按[动态注册中继](./management.md#动态注册中继)配置。网关须主动向本节点注册，初始 INVITE 使用独立的中继账号响应 407。双向联调时核对实际来源 IP、端口、协议和接收权限，检查每 20 秒的 OPTIONS 保活与双向 RTP。

当前路由发出 MD5 挑战。管理端可同时保存 SHA-512-256、SHA-256 和 MD5 摘要，实际可用算法取决于 `www_challenge` 的设置。对于旧版仅保存 SHA-256 的话机，可在路由中启用 SHA-256，或者在后台重新填写注册密码，补齐其他摘要。

| 注册响应 | 检查项 |
| --- | --- |
| 首次 `401 Unauthorized` | 正常的 Digest 挑战，客户端应带认证信息重试 |
| 重试后仍为 `401 Unauthorized` | 核对号码、注册密码、SIP 域名，以及客户端选择的 Digest 算法是否已有对应摘要 |
| `403 Registration Denied` | 检查所属账户和话机是否启用，核对 Go 进程与 OpenSIPS 配置所用数据库 |
| `503 Service Unavailable`，且 `P-Registrar-Error` 为 `Too many registered contacts` | 核对节点是否已加载带 `force-registration` 的注册路由 |
| `503 Registration Service Unavailable` | 检查本机 OpenVOS 进程、管理端口及数据库连接 |
| `200 OK` | 注册成功，「话机管理」自动更新在线状态 |

### 运营商中继 OPTIONS

业务配置加载后，即使还没有中继，定时器也会每 30 秒向 OpenVOS 查询探测目标。管理端正常且没有可探测的运营商中继时，接口返回 HTTP 200 和空正文。若 `opensips.log` 出现 `connect refused for http://127.0.0.1:8080/internal/trunks/probes`，请核对当时 OpenVOS 是否已启动、是否监听该地址和端口，以及 OpenSIPS 使用的入口文件。

```sh
systemctl show -p ExecStart opensips
ss -ltn 'sport = :8080'
curl --max-time 3 -sS -o /dev/null -w 'HTTP %{http_code}\n' 'http://127.0.0.1:8080/internal/trunks/probes?source=1'
```

隔离联调的 [回环入口](../opensips/lab/opensips.cfg) 不包含中继探测定时器。新版安装脚本新装时部署业务入口，OpenVOS 管理端启动前可能出现上述连接错误。安装脚本重跑时会保留已有 OpenSIPS 配置。业务节点启用反向代理后，仍需保留 OpenSIPS 能直接访问的本机管理端监听地址。

以下探测步骤适用于固定 IP 运营商。

- 在中继管理中设置运营商的对端地址。来话从另一组 IP、端口或协议发出时，在高级设置中单独指定来话来源。
- OpenSIPS 按数据包的实际来源 IP、源端口和传输协议匹配开启任一方向的运营商中继。匹配的 OPTIONS 返回 `200 OK`，未知来源的非 REGISTER 请求静默丢弃。已匹配中继的其他未支持方法返回 `405`。
- OpenSIPS 每 30 秒调用 TM 模块的 [`t_new_request()`](https://docs.opensips.org/manual/4-0/modules/tm/#func_t_new_request)，向允许送话的固定 IP 运营商发送 OPTIONS。TM 负责构造请求、重传和超时处理。探测只检查 SIP 可达性。
- 「中继管理」显示最近两分钟的 OPTIONS 应答和探测状态。仅 `200 OK` 表示主动探测成功。节点日志中的 `code=408` 可能是本地事务超时，`code=0` 表示本地未能发起请求。
- 固定 IP 运营商探测的 `Via` 和 `From` 优先使用发送套接字的 `as` 公告地址，其次使用具体绑定地址。通配监听且没有公告地址时，管理端通过本机内核查询到该对端的出口 IP，OpenSIPS 用它生成 `Via` 并加上 `rport`。`From` 保留用户名 `openvos`，省略默认端口 5060。TM 生成的 `Call-ID` 可能仍以 `@0.0.0.0` 结尾，该标识不参与回包选址。

出口 IP 是 NAT 转换前的地址。部署在 NAT 后时，在 `node.cfg` 对应的监听行用 `as` 填写**本节点**对外映射的 SIP 地址和端口。下例中的 `203.0.113.10:6060` 是示例值，请替换为实际映射。套接字公告地址也影响正常通话的 SIP 头。若 TCP 和 UDP 的映射不同，分别设置。

```cfg
socket=udp:0.0.0.0:5060 as 203.0.113.10:6060
```

升级时先更新并启动 `openvos`。新版 `/internal/trunks/probes?source=1` 按目标返回 `目标URI~本机出口IP`，不带参数时保留旧格式。缺少出口 IP 的目标本轮记为失败，检查到该对端的本机路由和管理端版本。TCP 和 UDP 均通过 UDP 套接字查询本机路由，查询不发送报文。若按协议或进程分别选路，请显式设置公告地址。

备份并同步更新 `modules.cfg` 和 `routes/trunk-options.cfg`，保留本机管理端口、媒体地址和 MI 套接字。新版加载 `textops` 并启用 TM 全局参数 `onreply_avp_mode=1`。先用 `opensips -V` 核对 4.x 版本，再执行 `opensips -C -f "/etc/opensips/opensips.cfg"`，通过后在存量通话结束时重启 OpenSIPS。仅重载路由无法应用模块参数。回退时成对恢复这两个配置文件，若修改过 `node.cfg` 也一并恢复，重新检查并重启。

### 通话并发控制

1. 先升级并启动 `openvos`。GORM 向业务库的 `extensions` 和 `trunks` 自动补齐 `max_calls`，旧记录默认不限，无需手动导入 SQL。
2. 按[号码变换升级与回退](./management.md#升级与回退)同步模块与路由，保留节点实际的管理端口、媒体地址和 MI 配置。新版使用 `cfgutils` 锁和 `dialog` 的 `callLimit` 对话计数。旧版路由不会执行并发限制。
3. 先用 `opensips -V` 核对 4.x 版本，再执行 `opensips -C -f "/etc/opensips/opensips.cfg"`。模块配置变更需要在存量通话结束后重启 OpenSIPS。将测试话机的[并发上限](./management.md#通话并发上限)设为 1，保持一路振铃或接通，再次呼叫应收到 `480 over limit`。结束第一路后重试应能转发。
4. 如需取消某项限制，在管理端将该项改回 0。若需回退版本，先按上述说明成套恢复模块与路由，检查并重启 OpenSIPS 后再回退管理端。保留业务库新增列。

### 运营商呼入联调

1. 中继管理中为来话运营商打开「接收」。核对来话来源 IP、源端口和传输协议。只有对端地址与实际来话来源不同时，才需要单独填写来话来源。
2. 在「呼入路由」新增并启用规则，选择来源运营商，填写完整被叫号码，例如 `12345`。默认取 INVITE 请求 URI 中的被叫，配置了运营商接收规则时取规整后的被叫。选择已启用账户下的分机或客户中继。分机必须已注册，客户中继必须开启「送话」。
3. 确认 RTPengine 的 NG 接口与 `modules.cfg` 中的 `rtpengine_sock` 一致，且 SIP 公告地址和 RTPengine 媒体地址均可由对应终端访问。升级时保留已有的 `database.local.cfg` 和节点的通告配置。
4. 更新 `openvos` 和 OpenSIPS 接入配置。执行 `opensips -C -f "/etc/opensips/opensips.cfg"` 检查，通过后在维护窗口重启。用运营商测试号码检查振铃、接听、双向音频、取消和挂断。

找不到可用呼入规则时返回 `404`，规则命中但分机离线时返回 `480`。当前呼入接收带 SDP 的初始 INVITE，支持接听、取消和挂断。

被叫挂断时，话机按收到的 INVITE 中的 `Record-Route` 发送 BYE。公网话机若收到 `0.0.0.0` 或不可达的内网地址，在 `node.cfg` 的相应监听行用 `as` 指定公网 SIP 地址和映射端口，例如 `socket=udp:0.0.0.0:5060 as 203.0.113.10:5060`。检查配置并重启后，重新发起一通电话，核对转发给话机的 INVITE 中的 `Record-Route` 及被叫 BYE 的实际目的地址。

### 分机呼出联调

1. 先升级管理端 `openvos`，再更新 OpenSIPS 的 `opensips.cfg`，按[号码变换升级与回退](./management.md#升级与回退)同步模块与路由。保留各节点的监听、公告地址和数据库参数。配置检查通过后在维护窗口重启。
2. 确认分机已注册，所属账户和话机均已启用。为该账户配置启用的呼出规则，选择已开启「送话」的运营商中继。在「匹配预览」选择该话机并输入实际拨号号码，核对出口和送出号码。
3. 用该分机拨出带 SDP 的测试呼叫。首个 INVITE 收到 `407 Proxy Authentication Required` 后，话机用注册账户凭据重发 INVITE。系统按路由被叫的最长前缀和同前缀优先级选出口，再执行出口号码变换和拨号规则。接通后核对双向音频、两端挂断和呼出记录。

持续收到 `407` 时检查话机的鉴权账号、密码及 From 域。返回 `404` 时核对分机和账户启停、号码前缀、规则启停和运营商中继的「送话」开关。`402 Insufficient Balance` 表示余额加欠费额度不足以发起该付费呼叫，`403 Rate Unavailable` 表示未匹配到可用的销售费率或成本费率。挂断后可从呼出话单详情核对扣费前后余额。

### OpenSIPS 信令日志

业务节点在 `/var/log/opensips/opensips.log` 写入运行日志和 SIP 事件。文件在收到第一条日志时创建，由 rsyslog 写入，默认权限为 `0640`。可按 Call-ID 核对 REGISTER、OPTIONS、INVITE 路由结果、应答、ACK、CANCEL 和 BYE。信令日志只记录排障字段。

运行 `bash install.sh --install` 时会自动配置日志服务。只需要为原有节点单独部署日志组件时，可在仓库根目录执行下列命令。

```sh
sudo apt-get install rsyslog logrotate
sudo install -m 0644 "opensips/logging/rsyslog.conf" "/etc/rsyslog.d/30-openvos-opensips.conf"
sudo install -m 0644 "opensips/logging/logrotate.conf" "/etc/logrotate.d/openvos-opensips"
sudo rsyslogd -N1
sudo systemctl enable --now rsyslog.service logrotate.timer
sudo systemctl restart rsyslog.service
```

已有节点在当前 `node.cfg` 合并下列日志设置，保留监听和公告地址。同步最新 `routes/main.cfg`、`routes/registration.cfg`、`routes/inbound.cfg` 和 `routes/outbound.cfg`。执行 `opensips -C -f "/etc/opensips/opensips.cfg"`，通过后在维护窗口加载。

```cfg
log_level=2
xlog_level=3
syslog_enabled=yes
syslog_facility=LOG_LOCAL0
syslog_name="opensips"
stderror_enabled=no
```

```sh
sudo tail -F "/var/log/opensips/opensips.log"
sudo grep -F -- 'call_id=替换为实际Call-ID' "/var/log/opensips/opensips.log"
sudo journalctl -t opensips -n 80 --no-pager
```

如果 journal 已有日志而文件未生成，检查 rsyslog 服务和配置。未注册分机的 INVITE 丢弃事件可临时将 `xlog_level` 调至 `4` 查看，排查完成后恢复为 `3`。轮转规则每日检查，达到 50 MiB 时可在下一次检查提前轮转，保留最近 14 个归档。

## 1. 安装 OpenSIPS 4.0

确认 `VERSION_CODENAME=trixie`。使用 OpenSIPS 官方稳定仓库，签名密钥只对这个源生效。

```sh
cat /etc/os-release
dpkg --print-architecture
apt-get update
apt-get install ca-certificates curl
curl -fsSL --retry 3 https://apt.opensips.org/opensips-org.gpg \
  -o /usr/share/keyrings/opensips-org.gpg
echo "deb [signed-by=/usr/share/keyrings/opensips-org.gpg]" \
  "https://apt.opensips.org trixie 4.0-releases" \
  > /etc/apt/sources.list.d/opensips.list
apt-get update
apt-cache policy opensips
```

确认候选版本为官方 4.0.x 后安装。回环只需要主包，后续业务模块和建表脚本可一起装齐。

```sh
apt-get install opensips
apt-get install opensips-auth-modules opensips-mysql-module \
  opensips-mysql-dbschema opensips-restclient-module
opensips -V
dpkg-query -W opensips opensips-auth-modules opensips-mysql-module \
  opensips-mysql-dbschema opensips-restclient-module
dpkg -L opensips | grep '/modules/rtpengine.so$'
dpkg -L opensips-mysql-dbschema | grep '\.sql$'
```

| 软件包 | 当前项目用到或计划使用的内容 |
| --- | --- |
| `opensips` | 内置 `proto_udp`，回环加载 `signaling sl tm rr maxfwd sipmsgops mi_datagram usrloc registrar dialog rtpengine` |
| `opensips` | 还提供 `auth_db permissions drouting acc`，当前配置未加载 |
| `opensips-auth-modules` | `auth`，配合 `auth_db` 做 Digest 鉴权 |
| `opensips-mysql-module`、`opensips-mysql-dbschema` | `db_mysql` 和 `/usr/share/opensips/mysql/` 下的原生 SQL，安装不会初始化业务库 |
| `opensips-restclient-module` | `rest_client`，预留给 Go 授权接口 |

主程序、模块和原生 SQL 使用同一发布版本。安装扩展包不会自动启用鉴权、数据库或计费。OpenSIPS 的 `rtpengine.so` 负责发送媒体控制指令，Linux 内核模块由下一节的 Debian 包提供。

## 2. 安装 RTPengine

Debian 13 默认仓库提供 12.5 系列。先在宿主机或有独立内核的完整虚拟机检查当前内核和头文件。容器共用宿主机内核，不能在普通容器中用 Debian 头文件替换 WSL 宿主内核的构建环境。

```sh
uname -r
systemd-detect-virt
apt-cache policy rtpengine rtpengine-daemon rtpengine-kernel-dkms "linux-headers-$(uname -r)"
apt-cache depends rtpengine
```

**需要内核转发**时，先确认当前内核有匹配的 headers，再安装元包。首次安装和升级时 DKMS 需要用它们构建模块。

```sh
apt-get install "linux-headers-$(uname -r)" dkms kmod nftables openssl
apt install rtpengine
rtpengine --version
dkms status -m rtpengine
modinfo -n xt_RTPENGINE
modprobe xt_RTPENGINE
lsmod | grep '^xt_RTPENGINE'
```

`rtpengine` 元包依赖 `rtpengine-daemon`、`rtpengine-kernel-dkms`、录音、性能测试和工具包。只需媒体进程和内核模块时可用 `apt-get install --no-install-recommends rtpengine-daemon rtpengine-kernel-dkms` 替代元包。只做用户态回环则只装 `rtpengine-daemon` 并用 `table = -1`。

如果运行的是 Debian 标准 amd64 内核，建议同时维护 `linux-image-amd64` 和 `linux-headers-amd64`，让后续升级同时拉取镜像和头文件。若旧内核头文件已下架，安装匹配的新内核和头文件，安排重启后重新检查 `uname -r`。自定义或云内核应使用供应方匹配的头文件。

## 3. 部署回环配置

[回环入口](../opensips/lab/opensips.cfg) 包含节点、模块和路由。监听 `127.0.0.1:5060/udp`，只接受本机模拟 PBX（5062）和话机（5064），话机号码为 1001。位置表在内存中，MI 使用权限 0600 的 `/tmp/openvos-mi.sock`。服务部署时建议改为 `/run/opensips/openvos-mi.sock`，通过受控服务身份访问。

[回环节点配置](../opensips/lab/node.cfg) 使用 Debian amd64 模块目录。其他架构按第 1 节查到的 `rtpengine.so` 所在目录调整 `mpath`。先检查仓库入口，再备份和安装。下列示例选用需要内核模块的配置。

```sh
opensips -V
opensips -C -f "$PWD/opensips/lab/opensips.cfg"
backup=$(mktemp -d /root/openvos-config.XXXXXXXX)
cp -a /etc/opensips /etc/rtpengine "$backup/"
printf '备份目录 %s\n' "$backup"
install -d /etc/opensips/routes
install -m 0644 opensips/lab/*.cfg /etc/opensips/
install -m 0644 opensips/lab/routes/*.cfg /etc/opensips/routes/
install -m 0644 rtpengine/rtpengine-kernel.conf /etc/rtpengine/rtpengine.conf
opensips -C -f /etc/opensips/opensips.cfg
```

| RTPengine 模板 | 运行方式 |
| --- | --- |
| [rtpengine-kernel.conf](../rtpengine/rtpengine-kernel.conf) | 宿主机验收使用 `table = 0` 和 `no-fallback = true`，内核接口不可用时启动失败，便于发现问题 |
| [rtpengine.conf](../rtpengine/rtpengine.conf) | Docker 测试使用 `table = -1`，明确禁用内核转发。宿主机要回退到用户态时也可以换用这个模板 |

两份模板均与 [OpenSIPS 回环模块参数](../opensips/lab/modules.cfg) 对齐，NG 监听 `127.0.0.1:2223/udp`，媒体端口为 UDP 30000–30100，挂断后立即清理。接入真实网络前应先实现来源校验、鉴权与路由，再按网卡地址设置 `interface`，有 NAT 时可用 `本机地址!通告地址`。仅对可信对端开放所需信令和媒体端口，NG 与 MI 保持私有。

配置检查成功且内核模块已加载后，先启动媒体服务再启动信令服务。安装过程可能已经启动默认配置，需重启使新参数生效。

```sh
systemctl enable rtpengine-daemon opensips
systemctl restart rtpengine-daemon && systemctl restart opensips
systemctl status rtpengine-daemon opensips --no-pager
journalctl -b -u rtpengine-daemon -u opensips -n 80 --no-pager
```

如需恢复，按备份目录还原被覆盖的配置，重新检查 OpenSIPS 再依次重启。仅切回用户态时，替换媒体模板并重启 `rtpengine-daemon` 即可，无需卸载模块。

## 4. 排查内核转发

Debian 13 的 `rtpengine` 元包会安装 DKMS 源文件。DKMS 为特定内核构建 `xt_RTPENGINE`，文件可能压缩成 `.ko.xz`。包已安装、当前内核能找到模块、模块已加载、媒体正在内核转发，需要逐项确认。以下检查在实际运行媒体服务的 Debian 主机上用 root 执行。

### 先检查包和当前内核

```sh
uname -r
dpkg-query -W rtpengine rtpengine-daemon rtpengine-kernel-dkms dkms
ls -ld "/lib/modules/$(uname -r)/build"
dkms status -m rtpengine
modinfo -n xt_RTPENGINE
modinfo -F vermagic xt_RTPENGINE
lsmod | grep '^xt_RTPENGINE'
journalctl -k -b --no-pager | grep -Ei 'rtpengine|module verification|lockdown|key was rejected'
journalctl -b -u rtpengine-daemon -n 80 --no-pager
```

| 观察结果 | 下一步 |
| --- | --- |
| 只有 `rtpengine-daemon` | 按第 2 节补装当前内核头文件和 `rtpengine-kernel-dkms`，无需安装录音等组件 |
| `modinfo` 报找不到模块，DKMS 未显示当前 `uname -r` 对应的 `installed` | 检查头文件、内核版本和构建日志。可用 `find /var/lib/dkms/rtpengine -name make.log -print` 定位日志。修复后执行下方重建命令 |
| DKMS 已安装到其他内核 | 核对运行内核与已安装镜像，给当前内核构建，或在维护窗口重启进入已有匹配模块的内核。不要跨内核复制模块 |
| `modinfo` 有路径，`lsmod` 无结果 | 执行 `modprobe xt_RTPENGINE` 并查看内核日志。若出现 `Key was rejected by service`，用 `mokutil --sb-state` 检查 Secure Boot，按 [Debian Secure Boot](https://wiki.debian.org/SecureBoot) 流程签名并注册 DKMS 公钥，重启确认 |
| 容器内出现 `Operation not permitted` | 检查宿主机内核、网络命名空间与权限。容器内安装 DKMS 不会获得独立内核。优先在独立 Debian 主机或完整虚拟机验证 |
| `lsmod` 有模块但服务仍回退 | 检查生效配置、服务日志、内核表和 nftables。Debian 包默认 `table = 0`，允许回退。仓库用户态模板显式设为 `-1` |

仅在修复头文件或构建问题后重试。若服务已在运行，先排空通话。以下命令从已安装的 DKMS 包定位模块版本，避免把 Debian 修订号当成 DKMS 版本。

```sh
src=$(dpkg -L rtpengine-kernel-dkms | grep '^/usr/src/rtpengine-.*/dkms.conf$')
version=$(basename "$(dirname "$src")")
dkms install -m rtpengine -v "${version#rtpengine-}" -k "$(uname -r)"
modinfo -n xt_RTPENGINE
modprobe xt_RTPENGINE
systemctl restart rtpengine-daemon
```

若手动加载有效但重启后丢失，可将单独一行 `xt_RTPENGINE` 写入 `/etc/modules-load.d/rtpengine.conf`，下次启动后复查。Debian 的 `/etc/modprobe.d/rtpengine.conf` 设置模块参数和 procfs 权限，单有这个文件不保证开机加载。

### 再检查内核表、规则和真实媒体

```sh
systemctl cat rtpengine-daemon
grep -E '^(\[|table|no-fallback|interface|listen-ng|nftables)' /etc/rtpengine/rtpengine.conf
ls -l /proc/rtpengine/
cat /proc/rtpengine/list
cat /proc/rtpengine/0/status
rtpengine --config-file=/etc/rtpengine/rtpengine.conf --nftables-status
nft list ruleset | grep -i -C 3 rtpengine
```

- 检查生效的 `[rtpengine]` 段。包示例末尾的 `[rtpengine-testing]` 是另一段。使用其他表号时替换路径中的 `0`。服务无法创建表时，检查 `/proc/rtpengine/control` 权限、`id rtpengine` 和 `/etc/modprobe.d/rtpengine.conf` 中的 UID/GID，以及同表号是否被占用。
- 12.5 默认由守护进程管理 nftables 的 `rtpengine` 链和入口跳转。软件包的 systemd 单元授予 `CAP_NET_ADMIN`。检查是否被本地覆盖、是否有防火墙重载清除了规则。避免重复添加旧版 iptables 规则或清空现有规则集。
- 用两个测试端点持续发送无需转码的双向 RTP。稳定通音数秒后，重复读取 `cat /proc/rtpengine/0/list`，核对本通话端口、双向包数或字节数持续增长，挂断后条目释放。空闲时没有流属正常现象，初始地址学习和需要用户态处理的媒体也可能不走内核。仅有 `lsmod` 或 `systemctl is-active rtpengine-daemon` 无法证明媒体已进入内核。

## 5. 隔离回环测试

Linux 或 WSL 用户需可访问 Docker。在仓库根目录执行。构建需要访问 Debian 和 OpenSIPS 软件源，复用已有镜像测试时无需联网。

```sh
bash dev/test.sh         # 构建软件包镜像并联调
bash dev/test.sh build   # 仅构建
bash dev/test.sh smoke   # 复用 openvos-apt:trixie
```

Windows PowerShell 可运行 `wsl.exe -d "Ubuntu-26.04" -u root -- bash "dev/test.sh"`，按本机发行版和 Docker 权限调整。升级软件包后如需绕过镜像缓存，先运行 `docker build --pull --no-cache -t openvos-apt:trixie dev`。

[测试脚本](../dev/smoke.py) 在禁用外网、移除 capabilities 的容器中以 UID 1000 启动两个服务，配置只读挂载，热重载和错误注入只修改临时副本。测试不安装 DKMS，不访问宿主机服务，也不运行上游源码单测。

### 2026-12-18 验证记录

| 环境 | 结果 |
| --- | --- |
| Debian 13.8 amd64 软件包 | OpenSIPS `4.0.3-1`，RTPengine `12.5.1.31-1+deb13u1`。配置检查返回 0，MI 列出 71 个命令，媒体节点可用 |
| 用户态回环 | 未知来源 403，注册前后查询 404 → 200，INVITE、ACK、双向 PCMU、通话中重载、BYE、CANCEL/487、媒体释放及注销通过。故意破坏脚本后检查返回 255、MI 返回 500，原路由仍生效 |
| 单独的 Debian 容器构建 DKMS | 使用 `linux-headers-amd64` 为 `6.12.122+deb13-amd64` 生成 `/lib/modules/6.12.122+deb13-amd64/updates/dkms/xt_RTPENGINE.ko.xz`，DKMS 显示 installed。精简容器缺少 OpenSSL，未验证签名 |
| 容器验收边界 | 运行内核为 WSL2 `6.18.58.1-microsoft-standard-WSL2`。无权限管理 nftables，未加载 Debian 模块。单独跳过规则管理后，严格模板因无法创建表 0 按预期退出。独立 Debian 虚拟机的 systemd 和内核转发结果见[安装验收记录](#安装验收记录) |

历史源码实验曾使用 RTPengine MR26 和用户态转发。这里的结果来自 Debian 软件包，不能用来推断其他版本的内核行为。

参考 [OpenSIPS 官方 APT](https://apt.opensips.org/)、[Debian 13 RTPengine 元包](https://packages.debian.org/trixie/rtpengine)、[DKMS 包](https://packages.debian.org/trixie/rtpengine-kernel-dkms)、[rtpengine(8)](https://manpages.debian.org/trixie/rtpengine-daemon/rtpengine.8.en.html) 和 [dkms(8)](https://manpages.debian.org/trixie/dkms/dkms.8.en.html)。
