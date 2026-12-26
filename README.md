# OpenVOS 系统

**当前版本 V1.1** · 面向单节点部署的 SIP 话务批发系统，在一个管理端维护客户和运营商接入、号码变换、话务计费、对账和运维。

提供 Go 管理服务及嵌入式 Web 界面，信令由 OpenSIPS 4.0.x 处理，媒体由 RTPengine 转发，业务数据保存在 MariaDB。推荐部署环境为 Debian 13 amd64。

**[Debian 13 安装与配置](./docs/debian13.md)** · [管理端使用与联调](./docs/management.md) · [版本升级](#从旧版本升级) · [管理端构建](#管理端单二进制发布)

## 当前功能

| 模块 | 功能 | 操作说明 |
| --- | --- | --- |
| 运营总览 | 查看实时并发、今日话务、应答率、呼出收支和待处理告警。四张卡片分别显示已注册分机、已注册中继、下级客户中继及运营商中继，可直达对应明细 | [运营总览](./docs/management.md#运营总览) |
| 账户与接入 | 管理客户账户、SIP 话机和中继。客户和运营商中继均支持固定 IP 或设备向平台动态注册，可独立控制接收、送话和并发上限。删除前检查关联配置和历史账务，符合条件的客户账户支持注销和恢复 | [动态注册中继](./docs/management.md#动态注册中继) · [删除与注销](./docs/management.md#删除配置与注销账户) |
| 呼入与呼出路由 | 呼入按来源运营商和完整 DID 匹配话机或客户中继。呼出按计费账户、最长被叫前缀和优先级选择运营商中继 | [运营商呼入](./docs/debian13.md#运营商呼入联调) · [分机呼出](./docs/debian13.md#分机呼出联调) |
| 拨号规则与号码变换 | 配置接入和送出阶段的主被叫改写、客户中继与话机映射。可测试未保存的规则，用已保存配置预览接入、路由、送出号码和计费账户，并从预览进入费用试算 | [拨号规则与号码变换](./docs/management.md#拨号规则与号码变换) |
| 计费与结算 | 支持预付费、后付费、销售与成本费率组、欠费额度、人工充值及流水。呼入免费，呼出接通并结束后按双方费率结算。客户可设置月最低消费并查看月结流水 | [计费管理](./docs/management.md#计费管理) · [运营商结算](./docs/management.md#运营商结算账户与对账) |
| 呼叫记录 | 按时间、方向、号码、结果或失败原因查询。点击「分析结果」逐行查看接入、号码变化、路由、目标、接听和费用，定位缺少路由、费率或权限等配置问题 | [呼叫记录](./docs/management.md#呼叫记录) · [排查呼叫失败](./docs/management.md#排查呼叫失败) |
| 话单与报表 | 按账期、账户、主被叫、接通时长或中继 IP 核对双方计费与实扣。支持客户话单和上家对账单的 CSV、PDF 导出，以及话务、客户、运营商、收支、失败分析等报表 | [导出对账单](./docs/management.md#导出客户话单和运营商对账单) · [呼叫报表](./docs/management.md#呼叫报表) |
| 系统运维 | 查看服务状态、实时呼叫和系统日志，可设置日志保留期。按需启用网页 SIP 信令跟踪、服务配置测试与发布。可设置 SMTP 测试邮件和企业微信余额告警 | [系统设置与呼叫监控](./docs/management.md#系统设置和呼叫监控) |

管理界面以 1920×1080 桌面使用为基准。侧栏可搜索菜单并显示完整版本号，登录页和管理页都可切换深浅主题。账户、费率、话单和充值记录中的只读金额统一保留 2 至 6 位小数，编辑和导出使用原值。

动态中继由设备向 OpenVOS 注册，平台向第三方主动注册和中继离线自动切换仍在规划中。付费呼出在发起时检查可用额度，接通并结束后按实际费用结算，长通话和多路并发可能使余额低于欠费下限。详见[中继开发待办](./docs/management.md#中继开发-todo)和[欠费额度](./docs/management.md#欠费额度)。

## 安装与首次登录

1. 在 Debian 13 amd64 主机上按下方步骤安装 OpenSIPS、RTPengine 和 MariaDB。
2. 构建 `openvos` 并部署到服务器。首次运行会生成 `openvos.toml`，按初始化结果填写 `[database]` 后再次启动。长期运行可配置 [systemd 服务](./docs/management.md#使用-systemd-启动)。
3. 打开管理端默认端口 `8080`，用初始账号 `admin`、密码 `openvos` 登录，按页面提示修改密码，再进入运营总览。通过反向代理部署时按[登录与访问控制](./docs/management.md#登录与访问控制)配置 HTTPS 和客户端 IP 转发。
4. 按账户、话机与中继、路由、费率的顺序开通业务。客户中继发起呼出需要显式开启对应开关。先用匹配预览和呼出试算核对规则，再用实际测试呼叫核对双向通音和话单。

## 安装基础服务

### 安装前先升级并重启

在 Debian 13 amd64 新主机上以 root 执行。**默认使用 RTPengine 内核转发，请先完成系统和内核升级，重启进入新内核后再运行安装脚本。** 脚本按当前运行的内核安装头文件，供 DKMS 编译 `xt_RTPENGINE`。这样能显著减少旧内核头文件已下架或版本不匹配导致的编译失败。

```sh
apt update && apt upgrade
```

确认升级成功且内核包没有被保留后，执行 `reboot`。重新登录后核对运行中的内核、已安装的内核镜像和对应的头文件包。

```sh
uname -r
ls /boot/vmlinuz-*
apt-cache policy "linux-headers-$(uname -r)"
```

确认 `uname -r` 与本次升级的 `vmlinuz-` 后缀一致，且头文件包有候选版本。若仍在运行旧内核，先检查引导项并重启进入新内核。

### 检查并安装服务

回到仓库根目录，先只读检查，再安装 OpenSIPS 4.0.x、RTPengine 和 MariaDB 11.8，并自动导入双库 SQL。

```sh
bash install.sh --check
bash install.sh --install
```

首次初始化双库时，按中文提示输入两次 MariaDB root 新密码，输入不回显。确认一致后脚本会替换原密码，用新密码登录并导入 SQL。已完成的部署重跑时保留密码。请使用交互式终端，远程执行时分配终端（如 `ssh -t`）。

已有的 OpenSIPS 和 RTPengine 软件包保留原配置。新装会部署 OpenSIPS 业务路由并接入本机数据库，默认使用 RTPengine 内核转发，只需用户态时改用 `bash install.sh --install --userspace`。安装脚本会配置 rsyslog 和 logrotate，将 OpenSIPS 日志写入 `/var/log/opensips/opensips.log` 并启用定时轮转。运行前阅读[安装范围和重跑规则](./docs/debian13.md#自动安装基础服务)。安装后[启动 OpenVOS 管理端](./docs/management.md#使用-systemd-启动)，再配置账户、话机、中继和路由。

### 安装后建议关闭内核自动升级

启用内核转发且使用 `unattended-upgrades` 的主机，建议安装验收后以 root 执行以下命令，让自动更新跳过内核镜像和头文件，避免重启后新内核缺少可用的 RTPengine 模块。其他软件仍按原策略自动更新。

```sh
printf '%s\n' 'Unattended-Upgrade::Package-Blacklist { "^linux-image-"; "^linux-headers-"; };' \
  > /etc/apt/apt.conf.d/52openvos-kernel
apt-config dump | grep 'Unattended-Upgrade::Package-Blacklist'
```

确认输出包含上述两条规则。**内核安全补丁也需手动安装。** 请定期在维护窗口升级内核和配套头文件，用 `dkms status` 确认新内核对应的 RTPengine 模块已安装，再重启并[验证内核转发](./docs/debian13.md#4-排查内核转发)。要恢复原自动更新策略，移除上述配置文件即可。

## 从旧版本升级

1. 备份业务库、`openvos.toml`、OpenSIPS 和 RTPengine 配置。如已启用 SMTP 或企业微信，同时备份配置目录中的 `openvos-notify.key`。
2. 构建并启动新版 `openvos`。程序在监听管理端口前使用 GORM 自动升级 `openvos` 业务库，保留已有数据、配置和管理员密码。旧部署如缺少业务库建表及改表权限，先按[业务库自动升级](./docs/database.md#业务库自动升级)更新授权。大话单库需为索引创建和报表回填预留时间与磁盘空间。
3. 同步 OpenSIPS 模块和对应路由，保留本机的数据库、监听、通告地址及媒体配置。[呼叫分析](./docs/management.md#排查呼叫失败)需要成套更新 `routes/inbound.cfg` 和 `routes/outbound.cfg`，才能记录接入拒绝、转发回执和节点失败原因。先确认 `opensips -V` 为 4.x，再运行 `opensips -C -f "/etc/opensips/opensips.cfg"`，通过后在维护窗口重启。另见[动态注册中继](./docs/management.md#动态注册中继)和[号码变换升级与回退](./docs/management.md#升级与回退)。
4. 云端或 NAT 部署主要核对 OpenSIPS 的 UDP、TCP `socket` 监听与通告地址，以及 RTPengine 的 `interface` 本机媒体地址。需要通告公网地址时，RTPengine 使用 `内网地址!公网地址` 格式。其他参数沿用节点现有值，配置错误可能导致服务无法启动。详见 [OpenSIPS 配置发布](./docs/management.md#在网页测试和发布-opensips-配置)和 [RTPengine 配置发布](./docs/management.md#在网页测试和发布-rtpengine-配置)。

## 联调与验收

| 场景 | 入口 |
| --- | --- |
| 信令和用户态媒体回环 | 仓库根目录运行 `bash dev/test.sh`，使用隔离的 Docker 环境 |
| 管理端、数据库与注册联调 | 参照[管理端隔离测试](./docs/management.md#隔离测试)，使用独立测试库和凭据 |
| RTPengine 内核媒体转发 | 在目标 Debian 宿主机检查内核模块、转发规则及双向通音，参照[内核转发排查](./docs/debian13.md#4-排查内核转发) |
| 信令排障 | 通过网页信令跟踪或按 Call-ID 查询 `/var/log/opensips/opensips.log`，参照[OpenSIPS 信令日志](./docs/debian13.md#opensips-信令日志) |

回环配置只用于隔离测试。部署前按实际节点的软件包补丁版本和[信令验收计划](./docs/opensips-configuration.md#5-后续演练与验收)核对注册、路由、计费与媒体行为。

## 仓库结构

```text
OpenVOS3000/
├── build.bat                 Windows 构建入口，默认交叉编译 Linux amd64 管理端
├── install.sh                Debian 13 基础服务与双库安装入口
├── dev/                      Debian 13 软件包镜像与隔离联调入口
├── opensips/                 OpenSIPS 入口配置、节点模板和模块参数
│   ├── routes/               注册、呼入呼出与中继探测
│   └── lab/                  隔离回环与媒体联调配置
├── rtpengine/                RTPengine 网卡、媒体端口和控制接口配置模板
├── backend/                  Go 模块根目录
│   ├── cmd/openvos/          单一可执行程序入口
│   └── internal/
│       ├── api/              Gin 管理 API 和内部通话授权接口
│       ├── account/          客户账户、话机归属和启停状态
│       ├── telephony/        SIP 中继、DID、呼出规则和号码改写
│       ├── billing/          费率、额度、话单结算、充值与月结
│       ├── opensips/         Go 侧原生表访问、MI 客户端和发布核验
│       ├── report/           话单汇总、历史回填与报表查询
│       ├── schema/           业务库启动迁移
│       └── webui/            嵌入前端静态资源并交给 Gin 提供访问
├── frontend/                 Next.js、React、Tailwind CSS 和 HeroUI
│   ├── public/               图标等公共资源
│   └── src/
│       ├── app/              页面、布局和路由
│       ├── components/       共享界面组件
│       └── lib/              API 客户端和通用工具
├── database/
│   ├── init.sh               新装检查、官方 SQL 导入、业务迁移和账号初始化
│   ├── opensips/             OpenSIPS 原生表访问授权
│   └── openvos/              新装业务库基础结构
└── docs/                     部署、管理端使用与联调文档
```

顶层 `opensips/` 和 `rtpengine/` 存放本项目维护的服务配置与脚本。`backend/internal/opensips/` 只放 Go 与 OpenSIPS 交互的代码。Gin 负责接口，业务包处理规则，GORM 访问 MariaDB，Zap 记录日志，Lumberjack 轮转日志，TOML 提供运行配置。

## 管理端单二进制发布

前后端源码分开维护。发布时将管理界面和 Go API 打包为一个 `openvos` 可执行文件。OpenSIPS、RTPengine 和数据库仍独立运行。

发布前修改仓库根目录 [version.json](./version.json) 中的 `version` 字段，填写含 `V` 前缀的完整版本号。重新构建前端和 Go 程序后，管理端左侧 OpenVOS 名称下方会显示该版本号。

### 在 Windows x64 上构建

在仓库根目录打开 PowerShell，执行 **`.\build.bat` 即可生成 Linux 版管理端**。整个构建在 Windows 本机完成，无需安装 WSL、Ubuntu、Docker 或 Linux 交叉编译工具链。

| PowerShell 命令 | 目标平台 | 输出文件 |
| --- | --- | --- |
| `.\build.bat` 或 `.\build.bat linux` | Linux amd64，部署到 Debian 13 | `backend/openvos` |
| `.\build.bat windows` | Windows x64，本机开发 | `backend/openvos.exe` |

`build.bat` 按锁文件安装前端依赖，运行前端测试并导出页面。Go 单元测试在 Windows 上运行，通过后按目标平台编译，并写入运营总览展示的编译时间。默认使用 `GOOS=linux`、`GOARCH=amd64`、`CGO_ENABLED=0` 和 `-tags web`。两种产物都由 Windows 版 UPX 压缩并通过 `upx -t` 校验。[PowerShell 构建脚本](./scripts/build.ps1)

看到 `Build complete` 后，将 `backend/openvos` 上传到 Debian 服务器，确认文件有执行权限，再按 [systemd 部署说明](./docs/management.md#使用-systemd-启动)启动。Linux 专用测试和[隔离联调](./docs/management.md#隔离测试)在 Linux 环境单独执行。

Go 最低版本由 [backend/go.mod](./backend/go.mod) 指定，当前为 1.26.10。脚本在构建进程内启用 `GOTOOLCHAIN=auto`，本机 Go 1.21 及以上可自动下载并缓存所需的工具链。

脚本还检查 Node.js 22.13+ 和前端锁定的 pnpm 12.30.1。Windows 缺少可用工具时，使用 `curl.exe` 和 `tar.exe` 下载并校验安装包，解压到 `.local/toolchains/`。Go 安装包优先使用阿里云镜像，失败时切换到 Go 中文下载站。Node.js、pnpm 及前端依赖使用 npmmirror，Go 模块默认优先使用 goproxy.cn。后续构建可复用工具，工具路径只在本次构建进程生效。

构建时优先使用 PATH 中的 UPX 5.2.0 或更新版本。需要补齐时，脚本会从 UPX 官方发布下载 Windows 压缩包，通过 SHA-256 校验后放入项目的工具目录。

### 在 Debian 13 上构建

预先准备构建工具和 UPX，然后在仓库根目录构建。

```sh
(cd frontend && pnpm install --frozen-lockfile && pnpm run build)
build_time=$(date -u +%Y-%m-%dT%H:%M:%SZ)
(cd backend && go build -tags web -ldflags "-X openvos/internal/systemstats.buildTime=$build_time" -o openvos ./cmd/openvos)
upx --best --lzma backend/openvos
upx -t backend/openvos
```

### 前端嵌入与首次启动

```text
frontend/ → Next.js 静态导出 → frontend/out/
                                    ↓ 构建时复制
backend/internal/webui/dist/ → go:embed → Go 编译 → openvos
```

1. Next.js 使用 `output: 'export'`。页面通过同源 `/api/` 读取实时数据。账户、话单等动态详情使用静态页面加查询参数，避免依赖请求时的服务端渲染或构建时枚举业务 ID。
2. 构建时把完整导出结果复制到 Go 包内的 `dist/`，清理 `dist/_next/static/` 中已经过期的构建文件，再通过 `//go:embed all:dist` 嵌入页面和静态资源。`out/` 和 `dist/` 均由构建生成，不提交到仓库。
3. Gin 从嵌入文件系统提供页面与资源。页面刷新应解析到对应的静态 HTML，未知 API 返回 API 错误。部署后无需 Node.js 或独立前端目录。OpenSIPS 调用的内部授权接口仅对受信服务开放。

首次在部署目录运行 `./openvos` 时，程序会在当前目录生成缺失的 `openvos.toml` 并退出。填写 `[database]` 的 `password` 后再次运行。可以用 `-config` 指定其他路径。配置模板随二进制内置，真实凭据不嵌入前端。[配置示例](./backend/internal/config/openvos.example.toml)

在支持 ANSI 的交互终端启动时，OpenVOS 字符画会以青绿色扫亮一次。使用 `NO_COLOR=1 ./openvos` 可关闭动画和颜色。通过 systemd 启动、重定向标准输出或终端空间不足时，只输出一次静态字符画。字符画不写入 JSON 业务日志，`-h` 和 `-reset_passwd` 均跳过显示。

### 管理界面字体

| 用途 | 字体 | 许可 |
|---|---|---|
| 中文菜单、标题和正文 | [Adobe 思源黑体简体中文](https://github.com/adobe-fonts/source-han-sans)，本地子集重命名为 OpenVOS Han | [SIL OFL 1.1](./frontend/public/fonts/OFL-SourceHanSans.txt) |
| 英文界面、运营总览大数字 | [Inter](https://fonts.google.com/specimen/Inter) | [SIL OFL 1.1](./frontend/public/fonts/OFL-Inter.txt) |
| 号码、IP、编码、金额明细、配置、日志和信令终端 | [JetBrains Mono](https://fonts.google.com/specimen/JetBrains+Mono)，关闭编程连字 | [SIL OFL 1.1](./frontend/public/fonts/OFL-JetBrainsMono.txt) |

[本地 WOFF2 文件](./frontend/src/app/fonts/)和许可随 `openvos` 发布。构建和访问页面均无需连接外部字体服务，客户端无需安装字体。浏览器按需加载界面用字、其他常用字和扩展字。字体文件名包含内容指纹，可在本地缓存，换版时自动请求有变化的文件。缺字时回退到本机字体。仅更新中文字库时才需运行[子集生成脚本](./dev/prepare_fonts.py)。PDF 对账单仍使用[服务端字体](./docs/management.md)。

## 数据库与配置边界

采用 Debian 13 自带的 MariaDB 11.8，同机部署 `opensips` 和 `openvos` 两个逻辑库。新装前执行 `bash database/init.sh check` 检查现有环境。开发机运行 `bash dev/test-db.sh` 可在临时容器验证建库、授权及 SIP 来源规则。

- `opensips` 原生库使用目标 OpenSIPS 4.x 软件包对应的官方 SQL，GORM 迁移仅作用于 `openvos` 业务库。
- `database/openvos/001_access.sql` 用于新装基础结构。账户、路由、计费、话单、报表和审计结构由新版 Go 程序在启动时检查并补齐，日常升级无需逐版导入 SQL。
- 管理页面与 API 由同一 `openvos` 进程提供。OpenSIPS 的内部授权接口和 MI 按节点配置在受信环境中使用。

详见[数据库与授权](./docs/database.md)、[OpenSIPS 配置管理与验收](./docs/opensips-configuration.md)及[首版技术评估](./docs/technical-assessment.md)。首版评估保留早期设计背景，当前操作以管理端和部署文档为准。
