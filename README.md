# 沧汀水下科技 · AI 销售工作台 (`cangting-agent`)

> [架构与模块基线 · #1](https://github.com/wax0629/cangting-agent/issues/1) · [工作台体验基线 · #2](https://github.com/wax0629/cangting-agent/issues/2) · [黑盒验收与评测基线 · #3](https://github.com/wax0629/cangting-agent/issues/3) · [协作规范 · AGENTS.md](AGENTS.md)

面向复杂 B2B 设备与工程服务销售场景（直销科研、渠道代理中转、多方直连）的 **AI 销售跟进工作台**。基于零 CGO 单二进制 Go Agent 微内核 [Eri](https://github.com/wax0629/Eri) 构建。

## 核心目标

协助销售人员在现场拜访后快速消化零散的多源材料（原项目卡、录音转写、随手记、微信记录与附件表格），完成：

1. **多源信息还原与时间线消解**：匿名说话人身份归因、行业术语/口误还原，自动识别并消解已被会后消息解答的旧疑问。
2. **项目卡更新与项目守则（`AGENT.md`）**：对比旧项目卡提出可溯源的更新项，维护项目分项进度、各方口径分歧与底线红线。
3. **人物档案与沟通边界**：基于角色预置模板与现场证据沉淀干系人诉求及面向个人的信息隔离墙（支持人工编辑锁定）。
4. **推进看板与独立防火墙审校**：统一管理待核实卡点、按 DDL 排序的待推进事项与跨项目串单分流；所有对外沟通草稿与业务交付件在落盘前均经独立防火墙审校，严防渠道串台与越界承诺。

## 业务原始材料

初始三次拜访业务材料位于 [`docs/materials/`](docs/materials/)：

- [`business-context.md`](docs/materials/business-context.md)：沧汀共享业务背景与「汐眼 S2」产品说明
- [`scenario-a-university.md`](docs/materials/scenario-a-university.md)：湾屿理工大学 · 海洋实验室
- [`scenario-b-bridge.md`](docs/materials/scenario-b-bridge.md)：北洄河跨河桥梁水下巡查
- [`scenario-c-reservoir.md`](docs/materials/scenario-c-reservoir.md)：砚湖水库大坝水下检查及进水口杂物清理
