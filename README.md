# OpenVOS 系统

SIP 话务批发系统，支持固定 IP 双向中继、话机注册、呼入呼出路由、预付费和后付费是首版目标。

**[Debian 13 安装与配置](./docs/debian13.md)** · [排查 RTPengine 内核转发](./docs/debian13.md#4-排查内核转发) · [隔离回环测试](./docs/debian13.md#5-隔离回环测试)

## 安装基础服务

在 Debian 13 amd64 主机的仓库根目录以 root 执行。先只读检查，再安装 OpenSIPS 4.0.x、RTPengine 和 MariaDB 11.8，并自动导入双库 SQL。

```sh
bash install.sh --check
bash install.sh --install
```

首次初始化双库时，按中文提示输入两次 MariaDB root 新密码，输入不回显。确认一致后脚本会替换原密码，用新密码登录并导入 SQL。已完成的部署重跑时保留密码。请使用交互式终端，远程执行时分配终端（如 `ssh -t`）。

已有的 OpenSIPS 和 RTPengine 软件包保留原配置。新装默认使用内核转发和回环地址，只需用户态时改用 `bash install.sh --install --userspace`。运行前阅读[安装范围和重跑规则](./docs/debian13.md#自动安装基础服务)。Go 管理端、前端及计费仍处于设计阶段。

## 推荐运行环境

- Debian 13（Trixie）使用 OpenSIPS 官方 `4.0-releases` 和 Debian 自带的 RTPengine 12.5 系列。实际版本以目标机 APT 候选包为准。
- 在仓库根目录运行 `bash dev/test.sh`，通过 Docker 验证信令和用户态媒体。回环配置无密码鉴权和计费授权，禁止直接对接公网。内核转发需在目标宿主机另行验收。

## 仓库结构

```text
OpenVOS3000/
├── install.sh                Debian 13 基础服务与双库安装入口
├── dev/                      Debian 13 软件包镜像与隔离联调入口
├── opensips/                 OpenSIPS 入口配置、节点模板和模块参数
│   └── routes/               回环注册、呼叫分流与媒体转发脚本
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
│   └── openvos/              业务库迁移脚本
└── docs/                     技术评估和演练记录
```

顶层 `opensips/` 和 `rtpengine/` 存放本项目维护的服务配置与脚本。`backend/internal/opensips/` 只放 Go 与 OpenSIPS 交互的代码。按设计，Gin 负责接口，业务包处理规则，GORM 访问数据库，Zap 记录日志。

## 管理端单二进制发布

前后端源码分开维护。发布时将管理界面、Go API 和计费逻辑打包为一个 `openvos` 可执行文件。OpenSIPS、RTPengine 和数据库仍独立运行。

```text
frontend/ → Next.js 静态导出 → frontend/out/
                                    ↓ 构建时复制
backend/internal/webui/dist/ → go:embed → Go 编译 → openvos
```

1. Next.js 使用 `output: 'export'`。页面通过同源 `/api/` 读取实时数据。账户、话单等动态详情使用静态页面加查询参数，避免依赖请求时的服务端渲染或构建时枚举业务 ID。
2. 构建时把完整导出结果同步到 Go 包内的 `dist/`。Go 的嵌入路径不能通过 `..` 引用同级前端工程。计划使用 `//go:embed all:dist` 保留 `_next/` 资源。两个产物目录均由构建生成，不提交到仓库。
3. Gin 从嵌入文件系统提供页面与资源。页面刷新应解析到对应的静态 HTML，未知 API 返回 API 错误。部署后无需 Node.js 或独立前端目录。OpenSIPS 调用的内部授权接口仅对受信服务开放。

后续验收时，将可执行文件单独放到空目录，验证首页、子页面刷新、`/_next/` 资源、API 响应及错误路径。配置文件和数据库凭据从运行环境提供，不嵌入前端。

## 数据库与配置边界

采用 Debian 13 自带的 MariaDB 11.8，同机部署 `opensips` 和 `openvos` 两个逻辑库。新装前执行 `bash database/init.sh check` 只读检查。开发机运行 `bash dev/test-db.sh` 可在一次性容器验证建库、授权及 SIP 来源规则。

- OpenSIPS 原生表跟随对应版本的官方脚本，Go 不对原生表执行自动迁移。
- 业务库首个迁移覆盖账户、话机、中继和呼入呼出规则。配置同步、鉴权和计费由后续业务实现。

详见[首版技术评估](./docs/technical-assessment.md)与 [OpenSIPS 配置管理及 WSL2 演练](./docs/opensips-configuration.md)。
