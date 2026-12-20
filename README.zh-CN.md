<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-light.svg" />
    <img src="docs/assets/logo.png" alt="MergeRail Logo" width="112" height="112" />
  </picture>
  <h1>MergeRail</h1>
  <p>
    <strong>轻量、自托管、AI-Native 的多 Forge（Gitea &amp; Forgejo）投机批处理合并队列引擎 — 专为个人专属 Runner 与多 AI Agent 并行开发打造。</strong>
  </p>

  <p>
    <a href="https://github.com/GeWuYou/mergerail/releases"><img src="https://img.shields.io/github/v/release/GeWuYou/mergerail?style=flat-square&color=2563eb&label=Release" alt="Latest Release" /></a>
    <a href="https://github.com/GeWuYou/mergerail/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/GeWuYou/mergerail/ci.yml?branch=main&style=flat-square&label=CI" alt="CI Status" /></a>
    <a href="https://github.com/GeWuYou/mergerail/pkgs/container/mergerail"><img src="https://img.shields.io/badge/GHCR-multi--arch%20amd64%2Farm64-0ea5e9?style=flat-square&logo=docker&logoColor=white" alt="GHCR Multi-Arch" /></a>
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.24+-00add8?style=flat-square&logo=go&logoColor=white" alt="Go 1.24+" /></a>
    <a href="https://react.dev/"><img src="https://img.shields.io/badge/React-19%20%2B%20Tailwind%20v4-61dafb?style=flat-square&logo=react&logoColor=0e121d" alt="React 19" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-16805a?style=flat-square" alt="MIT License" /></a>
  </p>

  <p>
    <a href="README.md">English</a> ·
    <strong>简体中文</strong> ·
    <a href="#快速部署">快速部署</a> ·
    <a href="#pr-入队模式">入队模式</a> ·
    <a href="#左上角一键验签自动更新">自动更新</a> ·
    <a href="#完整文档">文档索引</a>
  </p>
</div>

<br />

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/dashboard-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/dashboard-light.png" />
    <img src="docs/assets/dashboard-light.png" alt="MergeRail 控制台" width="100%" />
  </picture>
</div>

---

## 为什么需要 MergeRail？

当你同时启动多个 AI Agent 并行开发并在私有 Gitea 上密集产出 PR 时，往往会遇到两个典型痛点：
1. **人工盯盘与反复更新分支成本极高**：PR A 合入 `main` 后，PR B/C/D 立刻落后，需要手动点“更新分支 → 等 CI → 点合并”。
2. **个人专属 Runner 算力有限**：传统投机并发的 Merge Train 会瞬间挤爆单机 Runner，前置 PR 一旦失败，后续构建算力全部白费。

**MergeRail** 打包为单个 ~15 MB 静态 Go 二进制（内置纯 Go SQLite WAL 与 React 19 管理台），以**同仓严格串行 + 跨仓 Runner 算力池限流**彻底释放你的精力，同时把单机 Runner 利用率拉到最优。

| 核心能力 | 解决的问题 |
| :--- | :--- |
| **Runner 算力池动态限流** | 将共享同一台 Runner 的多个仓库划入同一个池（默认 `max_active=1`），硬件升级时在网页上毫秒级热扩容，无需重启。 |
| **双模式入队（标签 / 自动入队）** | 既支持保守的 `label` 标签入队，也支持面向 AI Agent 的 `auto_ready` 自动入队（自带防死循环保护与暂缓标签过滤）。 |
| **智能多米诺推进与冗余 CI 回收** | 已对齐 `main` 的 PR 自动跳过 `/update`；连续排空多个 PR 时自动取消被新提交覆盖的中间态 `main` CI，极大节省算力。 |
| **防假绿门禁与乐观锁防漂移** | 自动读取 Gitea 分支保护必填检查；`ci_appear_timeout_sec` 防止 0 检查假绿误合；合并时校验 `head_commit_id` 杜绝合入未测代码。 |
| **优先级插队与堆叠 PR 依赖** | 支持 `priority/urgent`、`priority/high`、`ci` 非抢占式插队，以及 PR 正文 `Depends-On: #123` 前置依赖拓扑排序。 |
| **首页价值仪表盘、ECharts 与 Prometheus `/metrics`** | 直观量化自动合入数、自动更新分支次数、拦截问题 PR、节省冗余 `main` CI 次数、端到端/排队/CI 耗时与 Webhook 健康度，并内置零依赖 OpenMetrics `/metrics` 指标端点。 |
| **完成历史、一键重试与全端响应式适配** | 独立 `/queues` 实时队列与历史双标签工作台，支持阶段实时计时、ETA 预估与被踢出 PR 一键重试；手机/平板端自动切换抽屉导航与卡片列表布局。 |
| **批量打包模式（Speculative Batching）** | 将同分支 2～N 条排队 PR 自动合成临时 `mq-batch-<id>` PR，本地精准踢出文本冲突 PR 并保留健康成员，只跑 **1 次 CI** 全绿后 `fast-forward-only` 秒合入 `main`，失败自动退回串行或二分定位坏 PR。 |
| **排队 PR 抢占式 CI 回收** | 可选开启 `cancel_queued_pr_ci`，当同仓已有活跃头节点或活跃 Batch 占用单机 Runner 时，自动取消排队中 PR 的无效 `pull_request` 流水线。 |
| **标准双 Token 登录、Gitea OAuth2 与 R1 权限模型** | 内存短期 HS256 Access JWT + 轮换 HttpOnly Refresh Token（含复用检测与整族吊销）、Gitea OAuth2 + PKCE 登录、`viewer`/`operator`/`admin` 11 项能力级 RBAC 与可吊销最小权限 `mrk_...` 服务 API Token。 |
| **独立版本检查与一键验签自动更新** | 点击左上角 Logo / 标题返回首页，点击下方独立版本号 / 检查更新按钮即可验签 GitHub Release、`VACUUM INTO` 热备份 SQLite、平滑重启并在失败时自动回滚。 |

---

## 控制台界面预览

采用通透浅色（**浅色通透 Airy Light**）与深海蓝灰（**深海蓝灰 Deep Slate**）双主题响应式工作台，内置 4 套主题强调色（星海蓝 / 绯樱粉 / 星夜紫 / 松林绿）、Apache ECharts 动态配色图表、手机/平板卡片自适应、`⌘K` 快捷命令面板与完整中英双语切换。

<table>
  <tr>
    <td width="50%">
      <img src="docs/assets/dashboard-light.png" alt="首页仪表盘 — 浅色模式" />
      <p align="center"><sub><strong>首页仪表盘（浅色模式）</strong> — 8 项核心价值 KPI、ECharts 吞吐趋势图、拦截归因分布与实时队列快照</sub></p>
    </td>
    <td width="50%">
      <img src="docs/assets/dashboard-dark.png" alt="首页仪表盘 — 深色模式" />
      <p align="center"><sub><strong>首页仪表盘（深色模式）</strong> — 多层次深海蓝灰表面与跟随主题配色的 ECharts SVG 遥测图表</sub></p>
    </td>
  </tr>
  <tr>
    <td colspan="2">
      <img src="docs/assets/policies-light.png" alt="动态策略与算力池" />
      <p align="center"><sub><strong>动态策略与算力池</strong> — CAS 乐观锁热更新入队模式、暂缓标签、超时节拍、算力池与单仓覆写</sub></p>
    </td>
  </tr>
</table>

---

## 状态机与调度原理

只需在 Gitea 全局配置 **1 个 System Webhook**，任意新旧仓库零改造自动接入；后台对账循环兜底所有重启或丢包场景。

```mermaid
flowchart LR
    PR["符合条件的 PR<br/>(标签或自动入队)"] --> Q["QUEUED<br/>(优先级 + FIFO)"]
    PR -. "存在未合入 Depends-On" .-> DEP["WAITING_DEP"]
    DEP --> Q
    Q -->|"算力池有空槽"| CHK["CHECKING_HEAD"]
    CHK -->|"落后于基线"| UPD["UPDATING<br/>(POST /pulls/update)"]
    CHK -->|"已对齐基线"| CI["WAITING_CI"]
    UPD --> CI
    UPD -. "合并冲突" .-> EJ["EJECTED<br/>(打 failed 标签 + 评论)"]
    CI -->|"必填检查全绿"| MRG["MERGING<br/>(head_commit_id 锁)"]
    CI -. "检查失败 / 超时" .-> EJ
    MRG --> DONE["MERGED<br/>(立刻唤醒下一条 PR)"]
```

### 三层动态策略热继承

所有运行参数均支持网页/API 实时热生效，无需重启容器：

```text
全局默认策略（SQLite / 控制台，CAS 版本乐观锁）
  └── 可选仓库内声明 .gitea/merge-queue.toml
        └── 单仓库实时覆写（控制台 / API 最高优先级）
```

---

## PR 入队模式

可在 **动态策略与池 → 全局默认策略** 或 **单仓覆写** 中实时切换 `enrollment_mode`：

| 模式 | 触发入队条件 | 安全护栏与失败重试机制 |
| :--- | :--- | :--- |
| **`label`** *（默认）* | PR 贴有入队标签（默认 `merge-queue`）时入队。 | 自动忽略 Draft PR 以及带有 `hold_labels` / `paused` 标签的 PR；被踢出时自动移除入队标签并打上 `merge-queue:failed`。 |
| **`auto_ready`** | 所有指向默认分支的开放、非 Draft PR **无需贴标签自动入队** — 特别适合多 AI Agent 自动提 PR 工作流。 | 自动跳过 Draft PR、`WIP:` / `[WIP]` / `Draft:` 标题、带有 `hold_labels`（默认 `do-not-merge`, `wip`, `hold`）的 PR 及非默认目标分支 PR。失败被踢出后会打上 `merge-queue:failed` **防止在同一提交上死循环重试**；当作者推送新 Commit（或手动移除 `failed` 标签）时自动清标并重新入队。 |

---

## 快速部署

### 1. 准备配置与编排文件

```bash
mkdir -p mergerail && cd mergerail
curl -fsSLO https://raw.githubusercontent.com/GeWuYou/mergerail/main/deployments/docker-compose.yml
curl -fsSLO https://raw.githubusercontent.com/GeWuYou/mergerail/main/deployments/config.example.yaml
```

创建 `.env`（请勿提交到 Git）：

```dotenv
MERGERAIL_FORGE_URL=https://gitea.example.com
MERGERAIL_FORGE_TOKEN=<专用机器人账号 PAT>
MERGERAIL_WEBHOOK_SECRET=<openssl rand -hex 32>
MERGERAIL_ADMIN_TOKEN=<openssl rand -hex 24>
```

### 2. 启动服务

```bash
# 标准启动（手动 docker compose pull 升级）
docker compose up -d

# 推荐：同时启用验签自动更新 Sidecar，解锁控制台左上角一键升级
MERGERAIL_UPDATE_EXECUTOR_TOKEN=$(openssl rand -hex 24) \
  docker compose --profile self-update up -d
```

打开 `http://127.0.0.1:8090`，使用 `MERGERAIL_ADMIN_TOKEN` 登录后，在 **仓库诊断** 确认分支保护状态，确认无误后关闭 **演练模式 (Dry-Run)** 即可投入生产。

### 3. 在 Gitea 配置一次全局 System Webhook

进入 Gitea **管理后台 → 系统 Webhook → 添加 Webhook**：

- **目标 URL**：`http://mergerail:8090/webhook/gitea`（或反代后的 HTTPS 地址）
- **密钥文本**：填写 `MERGERAIL_WEBHOOK_SECRET`
- **触发事件**：`合并请求`、`合并请求标签`、`合并请求同步`、`推送`、`提交状态` / `工作流运行`

完整的专用机器人账号与分支保护推荐配置见 [docs/forge-setup.md](docs/forge-setup.md)。

---

## 左上角一键验签自动更新

启用 `--profile self-update` 后，权限隔离的 `mergerail-updater` Sidecar 将接管升级流程，主服务继续以无特权 `nonroot` 身份运行（不挂载 `docker.sock`）：

1. **版本发现与清单验签**：点击左上角版本号，拉取最新 GitHub Release 并校验 `release-manifest.json` 的 SHA-256 哈希，锁定不可变的 `ghcr.io/...@sha256:...` 镜像摘要。
2. **升级前热备份**：自动对 SQLite 执行 `VACUUM INTO` 热备份落盘至 `/data/backups/`。
3. **平滑重建与健康验收**：通过纯 Go Docker Engine API（自动协商兼容 Docker 24–29+）拉取验签镜像、保留全部卷/环境变量/网络配置重建容器，并探活 `/api/v1/health`。
4. **失败自动回滚**：若新版本未能通过健康检查，Sidecar 自动恢复原版本容器。

详见 [docs/self-update.md](docs/self-update.md)。

---

## 原生 CLI 与 MCP Server（`mergerail`）

直接安装零运行时依赖的静态二进制（内置 `SHA256SUMS.txt` 强制校验）：

```sh
# Linux / macOS / WSL2
curl -fsSL https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.sh | sh

# Windows PowerShell
irm https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.ps1 | iex
```

常用命令：

```sh
mergerail auth login --url "https://your-mergerail-host"   # 一键浏览器 OAuth2 授权（无头环境可加 --device）
mergerail update --check                                   # 检查 / 验签自升级 CLI（别名：upgrade、self-update）
mergerail completion bash                                  # 生成 Shell 自动补全（bash | zsh | fish | powershell）
mergerail mcp                                              # 启动面向 AI Agent 的 stdio MCP Server
```

交互式终端默认每 24 小时静默检查一次新版本并仅向 `stderr` 提示（自动跳过 `mcp` / `--json` / CI / 非 TTY）；如需完全关闭可设置 `MERGERAIL_NO_UPDATE_NOTIFIER=1`。

---

## 自动 SemVer 版本计算与发布

版本号由 [`scripts/calc_next_version.py`](scripts/calc_next_version.py) 基于 Conventional Commits 自动计算，配合 [`git-cliff`](.github/cliff.toml) 自动生成发布说明：

- `BREAKING CHANGE` / `feat!:` → **主版本**递增（`0.x.y` 阶段升级次版本）
- `feat:` → **次版本**递增
- `fix:` / `perf:` / `refactor:` → **修订号**递增
- `.github/workflows/release.yml` → `publish.yml` 全自动构建多架构 GHCR 镜像（`amd64` / `arm64`）、静态压缩包、`SHA256SUMS.txt` 与 `release-manifest.json`。

---

## 完整文档

| 文档 | 说明 |
| :--- | :--- |
| [docs/security-and-auth.md](docs/security-and-auth.md) | 标准双 Token 会话、Gitea OAuth2 + PKCE、R1 能力级 RBAC、服务 API Token 与 Nginx 反代加固模板 |
| [docs/forge-setup.md](docs/forge-setup.md) | 专用机器人账号、PAT 权限、System Webhook、Batch 前置条件与分支保护配置指南 |
| [docs/architecture.md](docs/architecture.md) | 状态机不变量、防假绿校验、遥测指标与 SQLite WAL 表结构设计 |
| [docs/observability-and-ui.md](docs/observability-and-ui.md) | Prometheus `/metrics` 指标清单、分析 API、ECharts 规范与全端响应式设计契约 |
| [docs/dynamic-tuning.md](docs/dynamic-tuning.md) | Runner 算力池、三层热继承策略与 `.gitea/merge-queue.toml` 参考 |
| [docs/naming.md](docs/naming.md) | 引用标识注册表（`B-`/`A-`）、候选类型枚举、`.mergerail.toml` `[naming]` 模板预设与 AI/MCP/CLI 控制入口 |
| [docs/self-update.md](docs/self-update.md) | 签名清单校验、Sidecar 安全协议、备份与自动回滚机制 |
| [docs/conflict-resolver-spec.md](docs/conflict-resolver-spec.md) | 面向 AI / Worktree 自动解冲突的 `ConflictResolver` 插件接口规范 |
| [openapi/openapi.yaml](openapi/openapi.yaml) | 单一真相源 OpenAPI 3.0.3 契约（`oapi-codegen` + `openapi-typescript`） |

---

## 本地开发

```bash
just setup                # 安装 Go 依赖、代码生成工具与 Bun 前端依赖
just generate-api         # 根据 OpenAPI 契约重新生成 Go 服务端与 TS 类型
just check                # 执行 Go vet + race 测试、TS 类型检查 + Vitest 与完整构建
just dev-backend          # 本地启动 Go 后端 (:8090)
just dev-web              # 启动 Vite React 开发服务（内置 API/Webhook 代理）
```

---

## 开源协议

基于 [MIT License](LICENSE) 开源。
