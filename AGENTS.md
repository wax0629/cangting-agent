# Cangting Agent 研发协作规范

`cangting-agent` 是面向「沧汀水下科技」复杂 B2B 销售跟进场景的 AI 销售工作台，基于零 CGO 单二进制 Go Agent 微内核 [Eri](https://github.com/wax0629/Eri)（`pkg/core` + `pkg/tools`）与 React/Vite 三栏工作台构建。

用户当前指令优先于仓库约定。改动任何模块前，先核对下表对应的常开基线 Issue 与对应 **Slice 父 Issue** 中的唯一权威契约；契约与代码冲突时，先说明差异与依据，不得私自偏离已锁定的接口或放松护栏。

## 常开基线与 Slice 契约核对

使用 `gh issue view <编号>` 查阅最新基线与各 Slice 定稿契约：

| 变更范围 | 依据 |
| :--- | :--- |
| 四层系统架构、Slice M1–M5 职责边界与单向依赖不变量 | [#1 Proposal: 系统四层架构与核心模块边界基线](https://github.com/wax0629/cangting-agent/issues/1) |
| 三栏工作台布局、交互动线与前端状态联动基线 | [#2 Proposal: 销售工作台三栏视图与核心交互体验基线](https://github.com/wax0629/cangting-agent/issues/2) |
| 离线契约验收、真模型业务暗坑评测与裁判隔离防线 | [#3 Proposal: 独立黑盒验收与业务暗坑评测防线基线](https://github.com/wax0629/cangting-agent/issues/3) |
| Slice M1（`internal/workspace`）权威数据模型与种子契约 | [#4 Slice M1: 项目工作区、数据模型与初始种子资产](https://github.com/wax0629/cangting-agent/issues/4) |
| Slice M2（`internal/guard`）落盘门禁与独立防火墙审校契约 | [#15 Slice M2: 落盘确定性门禁与独立上下文防火墙审校](https://github.com/wax0629/cangting-agent/issues/15) |
| Slice M3（`internal/agent`）受控文件工具集与 Agent 装配契约 | [#24 Slice M3: Eri Agent 工具装配、上下文注入与项目会话运行](https://github.com/wax0629/cangting-agent/issues/24) |
| 具体开发子任务与局部验收条件 | 对应 Slice 下的开发 Sub-Issue |

## 架构分层与硬边界（由 `task check:deps` 门禁强制执行）

系统从上到下严格分为 4 层（外加外部独立裁判 `evals/`），依赖只能自上而下，禁止反向或跨界耦合：

1. **第 1 层 · Slice M1 `internal/workspace`（含 `seed`）**：工作区目录布局、纯净 `.md` 与 3 类精简 JSON 数据结构、去空白跨行证据子串匹配、前后 `ProjectDiff` 计算及初始种子包释放/重置。**零 LLM 依赖、零 HTTP 依赖**。
2. **第 2 层-A · Slice M2 `internal/guard`**：落盘前确定性门禁（`company/*` 对 AI 硬只读、格式与原文字面证据校验）+ 面向 `deliverables/` 的独立防火墙审校。**严禁导入 `eri/pkg/core/store` 或读取主会话聊天历史**，从包边界上物理杜绝主对话敏感底牌污染审校器。
3. **第 2 层-B · Slice M3 `internal/agent`**：基于 `eri/pkg/core` 与 `pkg/tools` 装配沧汀业务上下文注入（`ContextHook`）、文件工具集（禁挂 `bash`）与 `guard` 落盘钩子。不依赖 `internal/server`。
4. **第 3 层 · Slice M4 `internal/server`**：全局单工作区与 `Eri Runtime` 托管、业务 REST 接口、一键重置初始演示数据、`Eri` 单连接 SSE 事件流与前端静态产物嵌入。模型凭证仅由服务端环境变量只读注入，严禁暴露改 Key、命令执行或宿主机目录浏览接口。
5. **第 4 层 · Slice M5 `web/`**：三栏销售工作台前端（左项目导航 / 中四视图业务画布 / 右 Copilot 对话与轨迹），仅通过公开 HTTP REST + SSE 通信。
6. **外部裁判 `evals/`**：**严禁导入 `internal/*`、`cmd/*` 或 `scripts/*`**，仅通过公开 HTTP/SSE 或编译产物进程做黑盒验收与业务暗坑评测。开发任务 PR 不得通过弱化 `evals/` 断言来刷绿测试。

## 工作树隔离与 PR 交付规范

- **禁止硬编码与 Mock**：严禁针对特定拜访场景写死分支或假返回；所有业务材料必须经真实工作区读写与真实 Agent 循环处理。
- **工作树生命周期**：主仓保持在干净的 `main`，不在 `main` 直接开发功能。每个执行子 Issue 在独占工作树 `.worktrees/wip-<slug>`（对应 `feat/<slug>` 等分支）上编码测试；推送并创建 PR 拿到编号 `<N>` 后，使用 `git worktree move` 重命名为 `.worktrees/pr<N>-<slug>`。严禁触碰其他并行工作树，也不要自行合入 PR（留待主理人审查合并）。
- **禁止顺手改无关文件**：并行开发 PR 中严禁顺手修改 `README.md` 或超出本 Issue 范围的文件，避免无谓合并冲突。
- **代码与默认禁注释原则**：Go 构建保持 `CGO_ENABLED=0`。测试使用 `t.TempDir()` 真文件目录与 `ReplayProvider`（离线 `$0` 验证）。函数与测试内默认不写复述行为或步骤编号的废话注释（用清晰命名与表驱动 `t.Run` 表达意图），仅保留导出符号一句话说明与非显而易见的不变量/暗坑注释。
- **提交前门禁与 PR 正文规范**：
  - 开 PR 前在本工作树通过 `task check`（涉及 `web/` 时加跑 `task web:check` 与 `task build`）和 `git diff --check`。
  - PR 顶部注明关联：常开基线（`#1`/`#2`/`#3`）与 Slice 父单只用 `Refs #<N>`，完整解决的具体执行 Sub-Issue 用 `Closes #<N>`。
  - PR 正文与对话收工汇报遵守「三不报」（不列改动文件与行数流水账、不列函数增删清单、门禁全绿不贴大段原始日志），PR 正文采用正式四段结构（`## 变更摘要` / `## 核心设计与取舍`（含 Review 重点）/ `## 验证方式与结果` / `## 文档与后续`）。
