# Debian 13 同机 MariaDB 初始化

[OpenVOS 系统](../README.md) · [OpenSIPS 部署](./debian13.md) · [配置与发布](./opensips-configuration.md)

适用于 OpenSIPS 4.0.x 和 MariaDB 11.8 在同一台 Debian 13 服务器、两个目标库尚未创建的环境。RTPengine 无需访问这两个库。脚本只建库、建表和授权，不修改运行中的服务配置，不创建示例话机，也不会让现有 SIP 路由自动切换到数据库。

使用[基础服务安装入口](./debian13.md#自动安装基础服务)时会自动执行 `bash database/init.sh ensure`。新装完成后保存 `001_access.ok` 标记，重跑核验已识别的部署并确保业务库授权。已有库且缺少标记时停止，不会推测数据库归属。自动安装成功后可直接看第 3 节。以下步骤用于单独安装数据库。

## 业务库自动升级

**日常升级直接启动新版 `openvos`。** 在监听 HTTP 之前，[启动检查](../backend/internal/schema/schema.go)获取 MariaDB 命名锁，使用 GORM 检查业务库。认证表由 `AutoMigrate` 维护，五张初始接入表由 `Migrator` 补齐模型中缺失的列，保留现有 INET6、组合外键和 CHECK 约束。缺少管理员时写入初始密码的加盐哈希。重复启动不会覆盖已有密码。迁移失败会停止启动，MariaDB 已执行的 DDL 可能已生效，升级前请备份。

首次升级[动态注册中继](./management.md#动态注册中继)时，GORM 为 `trunks` 补齐 `access_mode`、`register_user`、`register_domain` 和 `registration_key`，旧中继默认使用 `fixed`。原有来话和送话的六个端点列改为允许 NULL，动态记录不占用固定地址唯一键。管理端只在配置变更时同步原生订户摘要。OpenSIPS 在注册时写入原生 `location` 的 `received` 和 `attr`，管理端只读有效位置，以注册标记排除旧凭据留下的记录。原生表结构不变。

费率组、费率条目和呼叫请求分别保存在 `rate_groups`、`rates`、`call_records`，由 GORM 自动维护。账户与中继新增可空的 `rate_group_id`，旧数据默认不绑定，客户中继未绑定时继承账户设置。不修改 OpenSIPS 原生话单表。

启动时为 `accounts` 补齐 `closed`，已有账户默认未注销。当前和已登记的归档话单表新增可空的运营商中继 ID `carrier_id` 及账户编码和运营商编码索引 `call_account_code`、`call_carrier_code`。旧话单不根据当前中继关系回填。首次升级大表时请预留创建索引的时间和磁盘空间。删除检查在同一可重复读快照中查询当前和归档话单，避免归档搬迁时漏查。

`accounts.balance`、`carrier_accounts.balance` 和 `recharges` 流水金额使用整数微元。充值时锁定对应账户，流水与余额在同一事务提交。客户和运营商共用唯一充值单号，`account_id` 与 `carrier_account_id` 仅有一个非零。旧流水的 `carrier_account_id` 默认为 0，重复启动保留余额和流水。旧版 `call_records` 自动补齐应答、结束、挂断方和 SIP 响应字段，保留历史请求。

两类账户的 `credit_limit` 同样使用整数微元，缺少该字段时自动补为 0。客户扣款表 `call_debits` 和运营商扣款表 `carrier_debits` 各以业务话单 ID 为主键，保留本侧账户 ID、金额、扣费时间和变动前后余额。结算时先锁话单，需要扣款时依次锁客户和运营商账户行。双方余额、扣费流水、告警任务和话单金额在同一事务提交。

`carrier_accounts` 保存运营商结算账号、默认成本费率组及计费设置。已有账户首次补列时设为启用、后付费，余额与额度为 0，关闭余额校验，告警阈值为空。新呼出保存当时的结算账户 ID、名称、账单账号与送出号码，并在费率快照写入 `DebitCarrier` 标记。未绑定结算账户及旧快照缺少该标记的呼叫只核算成本，不扣运营商余额。历史话单不重新结算。

`accounts` 的公司、手机和邮箱字段可以留空。`settings` 保存通知配置及加密凭据，`debt_notices` 用话单 ID 关联待发的企业微信通知。同一话单触发的客户欠费和运营商余额告警合并为一个任务，由 Go 进程异步发送。

北京时间每天 02:00 将此前日期的 `call_records` 逐批迁入 `call_records_YYYYMM`。月份以呼叫发起时间为准，服务启动时补跑到期归档。`call_archive_months` 登记月表，`call_archive_locations` 用原话单 ID 定位归档记录。每批在一个事务内完成写入月表、登记位置和迁出，扣费流水沿用原话单 ID，迟到的状态事件也可更新月表。单月查询合并该月归档表和仍在 `call_records` 中的同月记录。启动时检查已登记的月表并同步缺失字段。

呼叫报表由启动迁移创建 `report_marks`、`report_buckets` 和 `report_progress`。新话单（含接入或选路被拒）及有效信令事件在原事务中写入发起分钟和版本，使用 32 个槽位分散写入。归档搬迁本身不产生新标记。首次运行或统计口径升级时按时间索引读取各话单表的起止时间，再分批回填。进度表保存每日核对边界、检查截止和最近成功时间。统计口径版本 `summary_version` 和回填标记在同一事务中写入，确保已有的拒绝记录能补算，重启后继续处理未完成的任务。

启动迁移会为 `operation_logs` 补齐可空的 `finished_at`、任务状态索引和 `created_at` 索引，并在 `audit_settings` 初始化 90 天保留期限。重复启动保留已配置的天数。后台在启动后执行首次清理，已有日志也按保留期限处理。清理每批最多删除 1000 行，释放的 InnoDB 空间可供后续日志复用。

后台以 MariaDB 命名锁 `openvos.call_reports` 保证同一时间只有一个汇总进程。每个小时先在一致性快照中读取变更时段的当前话单、归档话单和两侧实扣流水，再在一个写事务中替换相应的分钟、小时、日及平台小计，并只清除版本未变化的标记。金额按整数微元写入 `DECIMAL(38,0)`。北京时间 01:00 起按小时重算前一天并回收该时段的分钟小计。迟到事件按发起时间重新汇总，重试不会累加旧金额。首次升级请为历史回填和新增索引留出时间及磁盘空间。

话单保存运营商侧的 `trunk_ip`。`connected_seconds` 由接听、结束时间生成，已有话单可直接按时长查询。新版本启动时，为在用表和已登记月表补齐主叫、被叫、中继 IP、接通秒数与发起时间的复合索引，新月表继承这些索引。号码精确或前缀匹配可用普通 B-tree。`*135*` 这类前导通配符查询需要在当天或选定月份内检查号码，仍可利用其他已设置的筛选条件缩小范围。大月表首次升级时，创建生成列和索引会延长启动时间。

**旧版部署仅需一次权限更新。** 旧版应用账号只有逐表读写权限，无法自行授权。在已由本项目初始化且保留完成标记的节点，用 root 在仓库根目录运行 `bash database/init.sh ensure`。脚本先核验原有部署，再为 `openvos@127.0.0.1` 配置 `openvos.*` 的读写及 CREATE、ALTER、INDEX 权限，不授予 DROP 或原生库结构变更权限。新版新装已包含这些权限，无需逐版执行 SQL。

Go 从 TOML 的 `[database]` 读取账号和两个库名，默认建议使用初始化生成的 `openvos` 应用账号。GORM 迁移只应用到 `name` 指定的业务库，`opensips_name` 指定的原生表使用对应 4.x 版本的官方 SQL。基础安装脚本创建默认的 `openvos` 和 `opensips` 库。接入已有的非默认库名时，应同步核对 MariaDB 授权和 OpenSIPS 的 `db_url`。

## 1. 确认版本与软件包

在服务器的仓库根目录以 root 操作。先看已安装版本和 APT 模拟结果，避免在业务期间顺带升级或重启 OpenSIPS。

```sh
opensips -V
dpkg-query -W opensips
apt-get update
apt-cache policy mariadb-server opensips opensips-mysql-module opensips-mysql-dbschema
v=$(dpkg-query -W -f='${Version}' opensips)
apt-get -s install mariadb-server mariadb-client openssl \
  "opensips-mysql-module=$v" "opensips-mysql-dbschema=$v"
```

确认 OpenSIPS 主包、驱动和 SQL 脚本版本完全相同。若 APT 缺对应版本，先核对 [4.0-releases 软件源](./debian13.md#1-安装-opensips-40)。不要用不同版本的脚本替代。已有 MariaDB 实例应先检查数据库归属和备份，避免覆盖既有部署。

```sh
apt-get install mariadb-server mariadb-client openssl \
  "opensips-mysql-module=$v" "opensips-mysql-dbschema=$v"
systemctl enable --now mariadb
mariadb --protocol=socket -e "SELECT VERSION(), @@bind_address, @@port, @@socket, @@read_only"
```

管理员通过 `/run/mysqld/mysqld.sock` 登录。两个应用账号通过 TCP 连接 `127.0.0.1:3306`。脚本按 Debian 默认 IPv4 回环监听检查，不需要对外开放 3306。若已有实例监听其他地址，先核查现有客户端，切勿直接修改绑定导致断连。

## 2. 先检查，再初始化

```sh
bash database/init.sh check
```

不带参数同样只读。检查服务和软件包版本、脚本文件、监听与可写状态、同名库和账号。若已有 `opensips` 或 `openvos` 库，或任意来源主机已有同名用户，脚本停止。已有库需要备份并比对 `opensips.version` 和业务迁移记录，另行制定增量方案。

**仅在确认是全新部署后执行一次**，请使用交互式终端，不要使用 `bash -x`。下列命令会修改 MariaDB 的 `root@localhost` 密码，创建两个数据库和两个本机应用账号。

```sh
bash database/init.sh init
```

### 密码与登录验证

安装入口和单独初始化共用以下中文提示。请在服务器终端中输入，字符不会显示。不要把密码写进命令、脚本或聊天消息。

```text
请修改 MariaDB 的 root 密码。已有密码将被替换，输入时不回显。
请输入 MariaDB 的 root 新密码：
请再次输入 MariaDB 的 root 新密码：
```

密码为空、全为空白或两次不一致时，脚本要求重新输入。确认前取消不会改密。首次初始化若已有 root 密码，两次确认后会替换旧密码。已识别的正常部署再次运行安装入口时不改密，也不会重新导入。

Debian 默认允许系统 root 经 Unix socket 维护 MariaDB。脚本保留这种认证方式，改密后使用新密码经 TCP 连接 `127.0.0.1:3306`，确认身份为 `root@localhost` 后才创建双库和执行授权。每次导入均通过匿名管道传递客户端配置，不保存 root 密码。请自行妥善保管新密码。可用以下命令单独验证，按客户端提示输入新密码。

```sh
mariadb --no-defaults --protocol=tcp -h 127.0.0.1 -u root -p -e "SELECT CURRENT_USER()"
```

若修改后无法通过 TCP 登录，脚本会在建库前停止。检查本机 root 账号匹配、名称解析和认证插件，不要为此开放远程 root。改密成功后，后续步骤失败不会自动恢复旧密码。

- [初始化脚本](../database/init.sh) 先重复检查，再依次创建 InnoDB 表、生成两个独立的随机密码、分配权限并实测两个账号登录。两个库使用 `utf8mb4_bin`，字符比较区分大小写。话机域名在写入和查询前应统一为小写。
- 终端只显示随机生成的 `/root/openvos-db.XXXXXXXX` 目录路径。目录权限 0700，客户端文件权限 0600。将凭据交给受控的密钥管理或独立的私有配置，勿提交 Git。不要改变整个目录的权限让服务读取另一个账号的密码。
- MariaDB DDL 隐式提交。失败时保留凭据目录、错误和已建对象，由管理员核查后补齐或从备份恢复。脚本不会自动清库或覆盖已有表。已完成安装的日常核对使用下节命令。

## 3. 核对结果

将路径替换为上一步实际输出的目录。以下命令只读，不需要在命令行写口令。

```sh
secrets=/root/openvos-db.XXXXXXXX
mariadb --defaults-file="$secrets/opensips.cnf" \
  -e "SELECT CURRENT_USER(); SELECT * FROM opensips.version ORDER BY table_name"
mariadb --defaults-file="$secrets/openvos.cnf" \
  -e "SELECT CURRENT_USER(); SHOW TABLES FROM openvos; SHOW GRANTS"
mariadb --protocol=socket -e "SELECT table_schema, engine, COUNT(*) AS n
  FROM information_schema.tables WHERE table_schema IN ('opensips','openvos')
  GROUP BY table_schema, engine"
```

OpenSIPS 4.0.3 实测原生库 13 张表（含 `version` 自身，12 条版本记录），业务库初始 5 张表。管理端启动后另有 2 张认证表。其他补丁版本以对应包的 SQL 为准。不要对外分享授权输出或认证字段。

### 原生库 opensips

按顺序使用 `/usr/share/opensips/mysql/` 下官方的 `*-create.sql`。保留原始定义，不由 GORM 自动迁移。

| 脚本 | 表 |
| --- | --- |
| `standard` | `version` |
| `auth_db` | `subscriber`、`uri` |
| `usrloc` | `location` |
| `permissions` | `address` |
| `drouting` | `dr_gateways`、`dr_rules`、`dr_carriers`、`dr_groups`、`dr_partitions` |
| `dialog` | `dialog` |
| `acc` | `acc`、`missed_calls` |

[原生表授权](../database/opensips/grants.sql) 区分运行与管理身份。`opensips` 可读鉴权和路由数据、维护注册和对话、写原始话单，不能访问业务库。`openvos` 可维护业务表和指定原生配置，读取注册与原始话单，不能查询话机密码摘要、写位置或在原生库建表。仅为当前单机、单分区设计授权，启用其他模块前还需逐项核对权限。

### 业务库 openvos

[001_access.sql](../database/openvos/001_access.sql) 为首个接入迁移。账户、话机和规则默认停用，中继两个方向默认关闭。

| 表 | 约束和用途 |
| --- | --- |
| `accounts` | 唯一账户编码，选择预付费或后付费 |
| `extensions` | 绑定账户，用户名和域名组合唯一，与原生话机对应，业务表不存密码 |
| `trunks` | 客户中继必须绑定账户，运营商中继不绑定账户。来源 IP、端口与协议组合唯一。管理端默认将对端地址同时用于来话匹配和出话，来话来源可另行配置 |
| `inbound_routes` | 来源中继和完整 DID 联合唯一，只能指定本账户的一台话机或一条客户中继 |
| `outbound_routes` | 同一账户、数字前缀和优先级组合唯一，保留前导零 |
| `admin_users` | 管理员用户名、bcrypt 密码哈希与首次改密标记 |
| `admin_login_ips` | 登录来源 IP、连续错误次数与封禁截止时间（Unix 秒） |

首版按单个本地监听入口、纯数字规范化号码设计。发布端还需校验运营商中继角色、方向权限和启停状态，并同步原生表与 MI。当前没有自动同步。计费管理支持费率试算、人工充值和呼出双侧结算，尚未实现通话中的额度冻结和续额。

## 4. 隔离验证与后续接入

在可使用 Docker 的 Linux 或 WSL 终端运行 `bash dev/test-db.sh`。构建使用 Debian 和 OpenSIPS 官方软件源。测试在无外网、无宿主端口映射的临时容器执行，数据库目录挂载 tmpfs，结束后自动销毁。测试账号及样例数据只用于容器内验证。

Debian 13 amd64、MariaDB 11.8.9、OpenSIPS 4.0.3 实测通过中文改密提示、终端隐藏输入、空密码和不一致重试、新密码独立登录、新装、重复执行保护、权限拒绝、归属约束、路由冲突和原始话单写入读取。测试还用 `db_mysql` 和 `permissions` 真实读取 `address`，回环 UDP 5062 的 OPTIONS 得到 200，5064 得到 403。

使用 `database/init.sh` 单独完成初始化后，可[启用数据库话机注册](./debian13.md#启用数据库话机注册)。新版 `install.sh` 新装时会配置此入口。管理端创建话机时在同一事务写入 `extensions` 和 `opensips.subscriber`，分别将 MD5、SHA-256、SHA-512-256 的 HA1 存入 `ha1`、`ha1_sha256`、`ha1_sha512t256`。更换注册密码、号码或域名时，在同一事务更新三个摘要。隔离联调的[回环配置](../opensips/lab/modules.cfg)使用内存位置表。
