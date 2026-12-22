# OpenVOS 系统

SIP 话务批发系统，支持固定 IP 与[动态注册中继](./docs/management.md#动态注册中继)、话机注册、呼入呼出路由、预付费和后付费。[中继开发待办](./docs/management.md#中继开发-todo)

**[Debian 13 安装与配置](./docs/debian13.md)** · [排查 RTPengine 内核转发](./docs/debian13.md#4-排查内核转发) · [隔离回环测试](./docs/debian13.md#5-隔离回环测试)

## 开发管理端

**管理端默认监听 `:8080`。** 首次通过网页登录使用 `admin` / `openvos`，完成改密后默认进入[运营总览](./docs/management.md#运营总览)，查看当前并发、今日话务、呼出收支和告警。同一 IP 连续 5 次账号或密码错误将被封禁 24 小时。[登录与访问控制](./docs/management.md#登录与访问控制)

每次启动时 Go 使用 GORM 自动检查和升级 `openvos` 业务库，保留已有数据和管理员密码。旧版部署首次升级请先看[业务库自动升级](./docs/database.md#业务库自动升级)，后续升级无需手动导入增量 SQL。

[管理端开发与注册联调](./docs/management.md)介绍构建、TOML 配置和隔离测试。管理端支持账户、话机、中继、呼入和呼出规则的维护与呼出匹配预览。[OpenSIPS 接入入口](./opensips/opensips.cfg)支持话机注册、运营商 OPTIONS 和按 DID 转发来话。[运营商呼入联调](./docs/debian13.md#运营商呼入联调)介绍上线前的检查。

[OpenSIPS 呼出路由](./docs/debian13.md#分机呼出联调)在 INVITE 鉴权后，按分机所属账户选择运营商中继。[计费管理](./docs/management.md#计费管理)支持费率试算、欠费额度和人工充值。呼入免费，呼出挂断时扣减客户应收及已绑定的[运营商结算账户](./docs/management.md#运营商结算账户与对账)成本。话单详情可核对双方扣费前后余额。

[拨号规则与号码变换](./docs/management.md#拨号规则与号码变换)支持接入和送出两个阶段的号码规整、客户中继与话机映射、按话机账户计费。客户中继主动呼出默认关闭。已有节点升级需同步更新 OpenSIPS 模块和路由配置。

业务节点的 OpenSIPS 信令日志位于 `/var/log/opensips/opensips.log`。安装日志规则后，可按 Call-ID 跟踪一次呼叫。[日志配置与查看方法](./docs/debian13.md#opensips-信令日志)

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

## 推荐运行环境

- Debian 13（Trixie）使用 OpenSIPS 官方 `4.0-releases` 和 Debian 自带的 RTPengine 12.5 系列。实际版本以目标机 APT 候选包为准。
- 在仓库根目录运行 `bash dev/test.sh`，通过 Docker 验证信令和用户态媒体。回环配置无密码鉴权和计费授权，禁止直接对接公网。内核转发需在目标宿主机另行验收。

## 仓库结构

```text
OpenVOS3000/
├── install.sh                Debian 13 基础服务与双库安装入口
├── dev/                      Debian 13 软件包镜像与隔离联调入口
├── opensips/                 OpenSIPS 入口配置、节点模板和模块参数
│   ├── routes/               数据库话机注册路由
│   └── lab/                  隔离回环与媒体联调配置
├── rtpengine/                RTPengine 网卡、媒体端口和控制接口配置模板
├── backend/                  Go 模块根目录
│   ├── cmd/openvos/          单一可执行程序入口
│   └── internal/
│       ├── api/              Gin 管理 API 和内部通话授权接口
│       ├── account/          客户账户、话机归属和启停状态
│       ├── telephony/        SIP 中继、DID、呼出规则和号码改写
│       ├── billing/          费率、余额冻结、续额、话单结算与流水
│       ├── opensips/         Go 侧原生表访问、MI 客户端和发布核验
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
└── docs/                     技术评估和演练记录
```

顶层 `opensips/` 和 `rtpengine/` 存放本项目维护的服务配置与脚本。`backend/internal/opensips/` 只放 Go 与 OpenSIPS 交互的代码。Gin 负责接口，业务包处理规则，GORM 访问 MariaDB，Zap 记录日志，Lumberjack 轮转日志，TOML 提供运行配置。

## 管理端单二进制发布

前后端源码分开维护。发布时将管理界面和 Go API 打包为一个 `openvos` 可执行文件。OpenSIPS、RTPengine 和数据库仍独立运行。

发布前修改仓库根目录 [version.json](./version.json) 中的 `version` 字段，填写含 `V` 前缀的完整版本号。重新构建前端和 Go 程序后，管理端左侧 OpenVOS 名称下方会显示该版本号。

在 Windows x64 的仓库根目录执行 `install.bat`，产物为 Debian 13 amd64 的 `backend/openvos`。执行 `install.bat windows` 可生成本机开发用的 `backend/openvos.exe`。两种产物均使用 UPX 压缩并通过 `upx -t` 校验。

Go 最低版本由 [backend/go.mod](./backend/go.mod) 指定，当前为 1.26.10。脚本在 Windows 构建和 WSL 测试时启用 `GOTOOLCHAIN=auto`。本机 Go 1.21 及以上可自动下载并缓存所需的工具链。使用 WSL 测试时，发行版内也需安装支持自动切换的 Go。

脚本还检查 Node.js 22.13+ 和前端锁定的 pnpm 12.30.1。Windows 缺少可用工具时，使用 `curl.exe` 和 `tar.exe` 下载并校验安装包，解压到 `.local/toolchains/`。Go 安装包优先使用阿里云镜像，失败时切换到 Go 中文下载站。Node.js、pnpm 及前端依赖使用 npmmirror，Go 模块默认优先使用 goproxy.cn。后续构建可复用工具，工具路径只在本次构建进程生效。

构建时优先使用 PATH 中的 UPX 5.2.0 或更新版本。需要补齐时，脚本会从 UPX 官方发布下载 Windows 压缩包，通过 SHA-256 校验后放入项目的工具目录。

在 Debian 上预先准备构建工具和 UPX，然后在仓库根目录构建。

```sh
(cd frontend && pnpm install --frozen-lockfile && pnpm run build)
(cd backend && go build -tags web -o openvos ./cmd/openvos)
upx --best --lzma backend/openvos
upx -t backend/openvos
```

```text
frontend/ → Next.js 静态导出 → frontend/out/
                                    ↓ 构建时复制
backend/internal/webui/dist/ → go:embed → Go 编译 → openvos
```

1. Next.js 使用 `output: 'export'`。页面通过同源 `/api/` 读取实时数据。账户、话单等动态详情使用静态页面加查询参数，避免依赖请求时的服务端渲染或构建时枚举业务 ID。
2. 构建时把完整导出结果复制到 Go 包内的 `dist/`，通过 `//go:embed all:dist` 保留 `_next/` 资源。两个目录都由构建生成，不提交到仓库。
3. Gin 从嵌入文件系统提供页面与资源。页面刷新应解析到对应的静态 HTML，未知 API 返回 API 错误。部署后无需 Node.js 或独立前端目录。OpenSIPS 调用的内部授权接口仅对受信服务开放。

首次在部署目录运行 `./openvos` 时，程序会在当前目录生成缺失的 `openvos.toml` 并退出。填写 `[database]` 的 `password` 后再次运行。可以用 `-config` 指定其他路径。配置模板随二进制内置，真实凭据不嵌入前端。[配置示例](./backend/internal/config/openvos.example.toml)

## 数据库与配置边界

采用 Debian 13 自带的 MariaDB 11.8，同机部署 `opensips` 和 `openvos` 两个逻辑库。新装前执行 `bash database/init.sh check` 只读检查。开发机运行 `bash dev/test-db.sh` 可在一次性容器验证建库、授权及 SIP 来源规则。

- OpenSIPS 原生表跟随对应版本的官方脚本，Go 不对原生表执行自动迁移。
- 业务库首个迁移覆盖账户、话机、中继和呼入呼出规则。配置同步、鉴权和计费由后续业务实现。

详见[首版技术评估](./docs/technical-assessment.md)与 [OpenSIPS 配置管理及 WSL2 演练](./docs/opensips-configuration.md)。
