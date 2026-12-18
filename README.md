# OpenVOS 系统

SIP 话务批发系统，支持固定 IP 双向中继、话机注册、呼入呼出路由、预付费和后付费是首版目标。

**已接入 OpenSIPS 4.0.3 和 RTPengine mr26.3.1.7 源码。** 两个服务可在 WSL 的 Debian 13 容器内编译并进行回环联调。Go 管理端、前端、数据库及计费仍处于设计阶段。

在仓库根目录的 WSL 终端运行 `bash dev/test.sh`，需要可访问 Docker 的用户。详见[源码版本、Windows 命令和测试记录](./docs/source-lab.md)。实验配置仅供隔离测试。

## 推荐运行环境

**部署和联调优先使用 Debian 12（Bookworm）或 Debian 13（Trixie）。**

- SIP 信令采用 **OpenSIPS 4.x**，首轮验证使用 4.0.x 稳定版。配置、模块、管理接口和原生建表脚本均以目标版本为准。
- 媒体中继推荐 **RTPengine MR26 系列**。Debian 12、13 默认仓库中的版本低于 MR26，部署前请[核对软件来源和版本](./docs/opensips-configuration.md#推荐部署环境)。

已在 Debian 13.8 容器验证基础信令和用户态媒体。Debian 12、跨网络通话和生产部署仍待验证。

## 仓库结构

```text
OpenVOS3000/
├── third_party/              上游 opensips/ 和 rtpengine/ 完整源码及许可
├── dev/                      Debian 编译环境、单元测试与隔离联调入口
├── opensips/                 OpenSIPS 入口配置、节点模板和模块参数
│   └── routes/               注册鉴权、呼入呼出、计费回调与转发脚本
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
│   ├── opensips/             官方建表脚本的版本说明与项目扩展
│   └── openvos/              业务库迁移脚本
└── docs/                     技术评估和演练记录
```

顶层 `opensips/` 和 `rtpengine/` 存放本项目维护的服务配置与脚本。两个服务分别编译为独立进程。`backend/internal/opensips/` 只放 Go 与 OpenSIPS 交互的代码。按设计，Gin 负责接口，业务包处理规则，GORM 访问数据库，Zap 记录日志。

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

沿用技术评估中的 MariaDB 基线，使用 MySQL 协议。若目标环境指定 Oracle MySQL，需单独验证建表脚本、驱动及计费事务兼容性。目录按数据归属划分，两套逻辑库可使用同一实例。

- OpenSIPS 原生表跟随对应版本的官方脚本，Go 不对原生表执行自动迁移。
- 业务库由项目维护。调整中继、路由和费率通过后台写库，按需调用 OpenSIPS 管理接口并核验生效状态。

详见[首版技术评估](./docs/technical-assessment.md)与 [OpenSIPS 配置管理及 WSL2 演练](./docs/opensips-configuration.md)。
