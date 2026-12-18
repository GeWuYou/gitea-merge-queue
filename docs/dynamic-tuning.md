# Dynamic Runtime Tuning & Scaling

`gitea-merge-queue` separates **static deployment secrets** (environment variables) from **dynamic runtime policies** (stored in SQLite, versioned with CAS, hot-reloaded in milliseconds with zero container restarts).

## 3-Layer Policy Precedence

1. **Global Policy** (`PUT /api/v1/policies/global` or React Console → Policies)
2. **Repository File** (optional `.gitea/merge-queue.toml` in the repository's default branch, TTL-cached)
3. **Per-Repository Live Override** (`PUT /api/v1/policies/repos/{owner}/{repo}` or React Console)

## Scaling Across Hardware Tiers

| Runner Capacity | Recommended Pool Config | `cancel_superseded_main_ci` |
| :--- | :--- | :--- |
| **Personal 1–2 slot runner** | Single pool (`max_active: 1`) across shared repos | `true` (saves ~40–50% runner time during merge bursts) |
| **Mid-size 4–8 slot host** | Split pools by team/project (`max_active: 2..4`) | `true` for heavy build repos, `false` for fast repos |
| **High-capacity runner cluster** | Per-repo independent pools or unlimited (`max_active: 10+`) | Optional; future `BatchStrategy` plugs into `scheduler.SchedulingStrategy` |

## Optional Repository `.gitea/merge-queue.toml`

```toml
merge_method = "merge"
update_style = "merge"
required_checks_mode = "branch_protection"
on_active_push = "reverify"
ci_timeout_min = 40
cancel_superseded_main_ci = true
superseded_main_workflows = ["ci.yml", "ci.yaml"]
```
