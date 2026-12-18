# Repository Guidelines

项目统一称为“OpenVOS 系统”，可执行文件和业务库均命名为 `openvos`。

部署与联调使用 [Debian 13 软件包](docs/debian13.md)。OpenSIPS 使用官方仓库，RTPengine 使用 Debian 仓库。项目维护配置与路由，上游源码不随仓库分发。

仅使用 OpenSIPS 4.x。当前以 4.0.x 稳定版为基线，配置、模块、管理接口（MI）和原生 SQL 脚本须与目标版本匹配。

Go 和前端仍在设计阶段，已有 SIP 和媒体回环测试。请先阅读 [README](README.md) 和[首版技术评估](docs/technical-assessment.md)，区分设计方案与已验证的行为。

## 模块与目录

- Go 程序入口规划在 `backend/cmd/openvos/`。`backend/internal/` 下的 `api` 处理 HTTP 请求，`account`、`telephony` 和 `billing` 分别处理账户、路由和计费规则。
- Next.js 页面、共享组件和工具分别放在 `frontend/src/` 下的 `app/`、`components/` 和 `lib/`。公共资源放在 `frontend/public/`。
- SIP 路由脚本放在 `opensips/routes/`，Go 集成代码放在 `backend/internal/opensips/`，媒体服务配置放在 `rtpengine/`。
- `database/opensips/` 对应 OpenSIPS 原生表，禁止用 GORM 自动迁移。业务库迁移脚本放在 `database/openvos/`。

## 构建与本地检查

目前没有 `go.mod`、`package.json` 或应用启动脚本。按发布方案，Next.js 静态导出到 `frontend/out/`，再复制到 `backend/internal/webui/dist/` 供 Go 嵌入。两个产物目录都不要提交。

- 提交前在仓库根目录运行 `git diff --check` 检查未暂存改动，用 `git diff --cached --check` 检查已暂存改动中的空白错误。
- 先用 `opensips -V` 确认并记录 4.x 版本，再用 `opensips -C -f "/path/to/opensips.cfg"` 检查配置。请替换为本地入口文件路径。

## 代码风格与命名

文档沿用简体中文。新增 Go 代码用 `gofmt` 格式化，使用制表符缩进、简短小写包名和驼峰式标识符，例如 `billing` 和 `ReserveBalance`。前端尚未配置格式化或静态检查工具。

## 测试与验收

在仓库根目录运行 `bash dev/test.sh` 验证用户态回环，内核转发另在 Debian 宿主机验收。初始化 Go 模块后，使用标准库 `testing`，将 `*_test.go` 与被测代码放在同一目录，在 `backend/` 运行 `go test ./...`。计费测试应覆盖并发冻结和重复结算，确认同一通话只扣款一次。

信令变更按[验收计划](docs/opensips-configuration.md#5-后续演练与验收)在隔离的 4.x 环境验证。记录模块版本、MI 返回值和实际 SIP 响应。旧版演练结果不能作为 4.x 验收依据。

## 提交与拉取请求

历史提交多用简短中文摘要，如“目录更新”。建议写明模块和动作，如“补充计费重复结算用例”。拉取请求请说明变更目的、影响范围、验证结果及未验证项。有相关议题时附链接，界面改动附截图，路由变更说明回退步骤。
