# Cangting Agent 深度代码审查指令（面向 Gemini 4 Carbon）

请使用**中文（zh-CN）**对本次打包的 **`cangting-agent`**（沧汀水下科技 AI 销售工作台）代码变更与相关源码执行一次高信噪比的深度 Code Review。
格式、命名风格等可由 `gofmt` / `golangci-lint` / `oxlint` 自动检查的细枝末节**不要展开**，请把全部算力集中在真正会导致线上故障、架构越界、护栏绕过、业务过度设计/过度防御、竞态死锁、不变量违背或假绿测试的问题上。

> **多轮评审与契约核对说明**：附件中除本次 Diff 与变更文件外，还自动附带了同包非测试兄弟源码、各 Slice 冻结契约文件（`internal/workspace/schema.go`、`internal/guard/contract.go`、`internal/agent/contract.go`、`scripts/checkdeps/main.go`）、关联 GitHub Issue（`<github_issue>`）以及历史 PR Review 讨论线程（`<github_pr_reviews>`）。请直接依据这些一手源码与契约做实证核对，切勿反推盲猜。

---

## 一、必须逐项核对的 Cangting Agent 架构与业务不变量红线

### 1. 零 CGO 与四层单向依赖（Issue #1 & `scripts/checkdeps`）
* 交付构建强制 `CGO_ENABLED=0`，严禁引入 `"C"` 或任何 CGO 依赖。
* 严格单向依赖：
  1. `internal/workspace`（含 `seed`）：**零 LLM 依赖（禁引 `eri/...`）、零 HTTP 依赖（禁引 `net/http`）**；
  2. `internal/guard`：**物理禁导 `eri/pkg/core/store`**，严禁接触主会话聊天历史；
  3. `internal/agent`：基于 `eri/pkg/core` 与 `eri/pkg/tools` 装配受控工具与上下文，禁导 `internal/server`；
  4. `internal/server` + `web/`：全局单工作区托管、REST + 单连接 SSE、静态产物嵌入，模型凭证仅从服务端环境变量只读注入，严禁暴露改 Key、命令执行或宿主机目录浏览接口；
  5. `evals/`：外部独立黑盒裁判，**严禁导入 `internal/*`、`cmd/*` 或 `scripts/*`**，开发 PR 严禁顺手修改 `evals/**` 弱化断言。

### 2. 核心数据、门禁与业务不变量（Issues #2 / #3 / #4 / #15 / #24）
1. **禁止场景硬编码与 Mock**：严禁针对 A（湾屿理工）/ B（北洄河桥梁）/ C（砚湖水库）特定文本写死分支或假返回。
2. **纯净 Markdown 与严格 JSON**：所有受管 `.md` 禁止包含 YAML Frontmatter（`---`）；所有受管 JSON 解码必须 `DisallowUnknownFields` 且空切片序列化为 `[]` 而非 `null`。
3. **原文证据防伪造**：所有 `EvidenceRef.quote` 去空白后须 `>= 4` 个有效字符，且必须一字不差命中对应 `sources/*.md` 去空白全文。
4. **分级写权限与防回退**：
   * `company/**` 及隐藏元数据（`.audits.json` / `.last_diff.json` / `.transfer_journal.json`）对 AI 硬只读（且在 `ls/grep/read` 中屏蔽隐藏文件与 `state.db`）；
   * `projects/<id>/sources/*.md` 对 AI **只增不改**（允许新建归档，严禁覆盖、编辑或删除既有原始证据）；
   * 人工已裁定为 `confirmed / dismissed` 的 `CardUpdate` 与 `resolved_by_user: true` 的 `BoardItem` **严禁被 AI 退回、篡改结论或删除**；
   * `rm` 仅允许删除未被当前 `board.json`（`deliverable_path`）引用的 `deliverables/**` 草稿并原子同步清理 `.audits.json`（失败须回滚）。
5. **物理隔离外发防火墙（Fail-Closed）**：写入或编辑 `deliverables/<person_id|_shared>/*.md` 必须经过零聊天历史的 `Reviewer`；任何 `redline` 未通过、漏检或审校器异常均必须 Fail-closed 拒绝落盘，通过后与 `.audits.json` 同步原子更新。

### 3. 工程边界、并发与反过度设计
* **并发与原子落盘**：核查锁粒度、锁外外部 LLM 调用后的二次校验（TOCTOU 防护）、软链逃逸防护、`context.Canceled` 响应、多文件联动更新的崩溃恢复或回滚。
* **克制与反过度防御**：对照关联 Issue 核查是否紧扣需求、严守 YAGNI；区分「对外公共入口 / AI 工具输入 / 磁盘持久化边界（须严防）」与「内部已校验可信路径（禁冗余套娃防御）」。
* **测试真有效**：必须使用 `t.TempDir()` 真工作区与离线 `$0` `ReplayProvider`/桩，覆盖变异反例与并发 `-race`，拒绝流于表面的假绿断言。

---

## 二、输出格式要求

1. **总体结论**：一句话给出合入建议（`建议直接合入` / `修复 P0/P1 后合入` / `需重新设计`）。
2. **客观必修缺陷（P0/P1，及少量高收益 P2）**：仅列出可由源码或契约直接实证的客观问题：
   * `P0 阻断（必须修）`：明确 Bug、护栏绕过、不变量/依赖红线违背、并发/安全隐患。
   * `P1 重要（强烈建议修）`：边界条件遗漏、契约偏差、明显过度设计或假绿测试、误导性报错。
   * `P2 建议（可选优化）`：仅在收益明显时提出，控制在 3 条以内。
   * 每条包含：**位置（`path:line`）**、**触发路径/反例**、**实际影响**、**最小修复建议**。无则直接写“无”，切勿凑数。
3. **需人类拍板的设计取舍（若有）**：涉及业务逻辑、产品/接口语义或架构权衡的事项，从实际业务场景和后果出发对比可选方案并给出明确推荐；无则写“无”。
4. **契约与不变量核对表**：仅列本次相关条目并标注 `PASS / RISK / FAIL`。
5. **最值得补的 2–3 个高信号测试用例**：给出具体输入、边界与断言点。
