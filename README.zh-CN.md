# gitea-merge-queue

[English README](README.md)

面向自建 **Gitea** 的轻量级、跨仓库通用、支持实时动态调优的 **合并队列（Merge Queue）** 服务。采用 **Go** 后端 + 内嵌 **React** 管理面板，单容器零外部依赖部署。

专为多 AI Agent 并行开发、个人低配/有限算力 Runner 场景设计，同时提供面向未来的动态扩容策略——当服务器算力升级时，无需重启容器即可在页面上动态调高 Runner 池并发度与仓库策略。

## 核心特性

- **新仓库接近零接入成本**：通过 Gitea 全局 System Webhook（`/admin/hooks`）一次接入，已有及未来新建仓库无需修改 Workflow、无需配置 Repo Secret，给 PR 贴上 `merge-queue` 标签即自动入队。
- **单仓严格串行 + 跨仓 Runner 池限流**：每仓同一时刻仅 1 个队首 PR 执行分支更新与合入前检查；支持将共享同一 Runner 的多个仓库编入同一 **Runner Pool** 并设置 `max_active` 并发上限，彻底杜绝多仓并发挤爆个人 Runner。
- **零重启热更新策略**：通过内嵌 React 控制台或 REST API 实时调整全局策略、Runner 池并发配额、单仓覆写（`dry_run`、`merge_method`、超时、跳过/取消中间态 `main` CI），即时生效。
- **强安全边界**：
  - 独立 Bot PAT 驱动 `/update` 与 `/merge`，彻底规避 Gitea Actions `GITEA_TOKEN` 防递归限制；
  - 合入前 `head_commit_id` 乐观锁 + `base_sha` 漂移二次校验，绝不合入未经检验的新提交；
  - 双源 CI 判定（Branch Protection 必填上下文 + Commit Status + Actions Runs）+ 防假绿超时；
  - 冲突/CI 失败/超时自动移除标签、评论失败原因并无缝顺延下一队首，绝不卡死队列。
- **插队优先级与依赖排序**：支持 `priority/urgent`、`priority/high`、`priority/low` 非抢占式插队，支持 PR 正文声明 `Depends-On: #123`。
- **队列排空期 `main` 冗余 CI 取消**：连续合入多个 PR 时，可选自动取消中间态 `push: main` 的重复 CI，仅保留队尾最终 `main` 校验，节省近半 Runner 核时。

## 快速开始

参见 [Gitea 接入指南](docs/gitea-setup.md) 与 [deployments/](deployments/) 目录下的 Compose 示例：

```bash
cp .env.example .env
cp deployments/config.example.yaml config.yaml
docker compose -f deployments/docker-compose.gitea-sidecar.yml up -d
```

管理面板默认仅绑定 `127.0.0.1:8090`，推荐通过 SSH 隧道安全访问：

```bash
ssh -L 8090:127.0.0.1:8090 root@your-server
```

## 文档导航

- [架构设计](docs/architecture.md)
- [Gitea 部署与接入指南](docs/gitea-setup.md)
- [动态调优与扩容指南](docs/dynamic-tuning.md)
- [二期冲突自动解决扩展契约](docs/conflict-resolver-spec.md)
- [OpenAPI 3.1 接口契约](openapi/openapi.yaml)

## 开源协议

[MIT](LICENSE)
