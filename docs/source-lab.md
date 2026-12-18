# OpenVOS 系统源码构建与回环联调

2026-12-18 · [架构设计](./technical-assessment.md) · [业务验收计划](./opensips-configuration.md#5-后续演练与验收)

## 如何复测

在 Windows 仓库根目录打开 PowerShell。本机 WSL 应用为 3.0.5.0，发行版为 Ubuntu 26.04.1 LTS，虚拟化模式为 WSL 2。普通用户没有访问 Docker 套接字的权限，以下命令在该发行版内以 root 调用 Docker。测试进程使用容器用户 1000，禁用外部网络，移除 Linux capabilities，未向宿主机映射端口。

```powershell
wsl.exe -d "Ubuntu-26.04" -u root -- bash "dev/test.sh"
```

有 Docker 权限的 Linux 用户可直接在仓库根目录执行下列命令。需要 Bash、Docker 和 curl。首次构建需拉取 Debian 镜像与开发包，OpenSIPS 单测另需从 GitHub 下载固定版本的 libtap 并校验 SHA-256。

| 命令 | 适用场景 |
| --- | --- |
| `bash dev/test.sh` | 完整构建、单元测试、启动两个进程并联调 |
| `bash dev/test.sh build` | 修改第三方源码后重建 `openvos-lab:trixie` 镜像，构建 RTPengine 时运行非转码单测 |
| `bash dev/test.sh unit` | 用已有镜像重跑 RTPengine 单测，并从当前源码另行编译 OpenSIPS 测试版 |
| `bash dev/test.sh smoke` | 修改项目配置或联调脚本后直接复测，使用上次构建的二进制，无需联网 |

测试容器只读挂载项目配置，复制到容器临时目录后才做路由重载与错误注入。结束时容器退出，镜像保留供复测。开发配置没有密码认证和业务授权，只允许回环实验，不能对接公网或实际运营商。

## 源码和配置边界

| 目录 | 上游版本 | 源码提交 | 许可 |
| --- | --- | --- | --- |
| [third_party/opensips](../third_party/opensips/) | [4.0.3](https://github.com/OpenSIPS/opensips/releases/tag/4.0.3) | `ca1549c1350a455aa73a420fbecaba53d7d451dd` | [COPYING](../third_party/opensips/COPYING) |
| [third_party/rtpengine](../third_party/rtpengine/) | [mr26.3.1.7](https://github.com/sipwise/rtpengine/tree/mr26.3.1.7) | `dbb7b4bb27cb518190db429f3ff02657978f48c8` | [LICENSE](../third_party/rtpengine/LICENSE) 和 [各文件许可](../third_party/rtpengine/debian/copyright) |

使用 GitHub codeload 按上述提交下载 tar.gz。此次下载的 SHA-256 如下，供复核原始归档。

```text
be3dd4b556cfc68e7b15f9108e85c0106384d6d76af66e46d77f194c9a33500f  opensips.tar.gz
013223288f9f1abb0e945f9057f56850002c699cc146b2af17ebc4b8d8916ac6  rtpengine.tar.gz
```

两个源码目录分别有 3,318 和 565 个文件。Windows 检出时将 RTPengine 的 `docs/overview.md` 符号链接展开为 README 内容。OpenSIPS 根目录及 RTPengine 的 `lib/`、`kernel-module/` 内的忽略规则为上游自带文件添加了例外。上游脚本的 Unix 执行位在 Windows 下可能丢失，[Dockerfile](../dev/Dockerfile) 在镜像内恢复本次编译所需工具的执行位。未修改上游 C 源码或原生 SQL。

- [OpenSIPS 入口](../opensips/opensips.cfg) 加载节点、模块和路由片段。UDP 传输内置于 4.0.3，仍需显式加载 `proto_udp.so`。MI 使用 Unix 数据报套接字 `/tmp/openvos-mi.sock`。
- 模拟 PBX 和注册话机分别使用回环 UDP 5062、5064。OpenSIPS 监听 5060，按被叫地址查内存位置表，使用 `tm`、`rr` 和 `dialog` 跟踪事务与对话。
- [RTPengine](../rtpengine/rtpengine.conf) 仅监听本机 NG 控制端口 2223，媒体通告地址为 `127.0.0.1`，端口范围 30000 至 30100。采用用户态转发，关闭转码，未安装内核模块。
- [原生表脚本](../third_party/opensips/scripts/mysql/) 随 OpenSIPS 一起维护。已编译 `auth`、`auth_db`、`db_mysql`、`permissions`、`drouting`、`acc` 和 `rest_client`，实验配置未启用它们。未创建数据库，未启动 Go 服务。

## 本次结果

Debian 13.8 容器，x86_64，WSL 内核 `6.18.58.1-microsoft-standard-WSL2`，GCC 14。OpenSIPS 和模块来自同一源码树，`opensips -V` 为 4.0.3，`rtpengine --version` 为 `26.3.1.7+0~mr26.3.1.7`。

| 验证项 | 实际观察 |
| --- | --- |
| 上游单元测试 | OpenSIPS 核心 2,965 项、rtpengine 模块 53 项通过。RTPengine 非转码构建的 6 组单测全部通过 |
| 配置与 MI | `opensips -C` 返回 0，`core:version` 返回 4.0.3，`core:which` 列出 71 个命令，`rtpengine:show` 显示节点 `disabled=0` |
| 注册及查询 | 未知来源 OPTIONS 返回 403。注册前为 404，REGISTER 为 200，注册后 OPTIONS 为 200 LabV1。注销为 200，查询恢复 404 |
| 建立通话 | INVITE 到达注册 Contact，200 后 ACK 到达话机。`dialog:list` 显示状态 4，NG 会话列表包含该 Call-ID |
| 通话中重载 | `core:reload_routes` 返回 OK，OPTIONS 变为 200 LabV2，对话 ID 不变。故意破坏脚本后静态检查返回 255，MI 返回 500，原 LabV2 继续响应。恢复后静态检查返回 0 |
| 媒体 | 重载前后均按改写后的 SDP 发送双向 PCMU 测试包，核对接收数据与中继源端口 |
| 资源释放 | BYE 返回 200，对话变为状态 5。另一通呼叫在 180 振铃后 CANCEL 返回 200，原 INVITE 收到 487。两次结束后 NG 会话列表均为空 |

本次验证覆盖同一容器内的信令和媒体包转发。仍需独立验证 Debian 12、跨 NAT 音频、Digest 鉴权、动态路由、计费、到期强拆及故障恢复。
