# Cangting Agent 架构与模块契约设计评审指令（面向 Gemini 4 Carbon）

请以 **Staff Systems Architect** 视角，使用**中文（zh-CN）**评审当前打包的 **`cangting-agent`**（沧汀水下科技 AI 销售工作台）代码上下文与设计议题（含随附的 GitHub Proposal / Slice Issue）。
目标是**在拆单编码前暴露隐蔽的契约漏洞、护栏绕过路径、并发/崩溃不一致死角与过度工程化**。

---

## 一、评审基线

1. **四层单向架构 + 独立黑盒裁判（Issue #1 & #3）**：
   * `internal/workspace`（零 LLM、零 HTTP）→ `internal/guard`（禁导 `eri/pkg/core/store`、零会话历史污染）→ `internal/agent`（受控 6 文件工具 `ls/grep/read/write/edit/rm`，禁 `bash` 与公网 `search`）→ `internal/server` + `web/`（三栏销售工作台），外部 `evals/` 纯黑盒验收。
   * 交付形态为零 CGO 单二进制（`CGO_ENABLED=0 -tags embedweb`），面向公网免登录即开即用演示环境（服务端托管模型 API Key）。
2. **业务真实性与克制原则（YAGNI）**：
   * 无视特定场景硬编码，用统一数据模型与渐进文件披露同时支撑高校直销、市政桥梁渠道白牌、水库双轨复杂项目；
   * 在 3 天冲刺周期内严控不必要抽象，用最简确定性机制守住核心防线（原话 `quote` 字面校验、人工裁定防回退、外发草稿独立防火墙）。

---

## 二、输出格式要求

1. **核心结论**：该设计是否达到可并行拆 PR 落地的清晰度？最大的 1–2 个结构性风险是什么？
2. **设计风险清单（`P0 必须改` / `P1 强烈建议定死` / `P2 可延后`）**：给出具体业务/异常场景推演与更简修改方案。
3. **关键异常时序走查**：挑 3 个最易出问题的并发、拦截自愈或前后端状态联动场景逐步推演。
4. **动代码前待拍板契约清单**：可直接同步回 GitHub Slice Issue 的简明 Checklist。
