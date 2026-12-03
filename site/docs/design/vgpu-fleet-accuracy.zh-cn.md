# vGPU 集群视图准确性 — 资源池成员、策略说明与加速卡页面

| 属性 | 内容 |
| --- | --- |
| 功能点 | HAMi vGPU 集群视图的四个缺陷：用 HAMi 的 opt-in 标签（`gpu=on`）创建的资源池节点数始终为 0；资源池页面没有说明三个放置策略；加速卡页面把整卡容量与 vGPU 切片容量混在一起；vGPU 节点的卡数、节点数与已分配/总计单位都不正确 |
| 文档范围 | 根因、决策、修正后的单位模型（物理卡 vs vGPU 切片）、重新设计的 `/admin/accelerators` 页面、资源池页面的策略说明，以及编号验收条件 |
| 归属模块 | `Controller`（inventory 快照：全部节点标签、HAMi 注册注解、切片资源）、`vgpu`（成员匹配）、`accelerator`（投影与卡型汇总）、`pkg/accelerator`（资源分类）、`pkg/server` 网关、`web` 管理控制台 |
| 相关文档 | [加速卡清单与健康状态](./accelerator-inventory.zh-cn.md) — 本文修正的集群投影 · [基于 HAMI 的 vGPU 切片资源池](./vgpu-slicing-pool.zh-cn.md) — 资源池成员与放置策略 · [架构设计](./architecture.zh-cn.md) — §2.3 异构算力、§2.7 Controller · [控制台双面隔离](./console-surface-separation.zh-cn.md) |
| 状态 | 已实现 |

---

## 1. 背景

一台 HAMi 管理集群在一次运维会话中暴露了四个缺陷。四者都是投影缺陷：平台采集到了正确的
Kubernetes 事实，但在投影中丢弃、错误定型或错误渲染了它们。

| # | 现象 | 观察到的数据 |
| --- | --- | --- |
| 1 | 使用 HAMi opt-in 标签 `gpu=on` 创建的 vGPU 资源池**节点数始终为 0**，而携带该标签的节点健康且正在运行切片 | 该池的 `node_count` 为 0；同一节点在加速卡页面上可见 |
| 2 | 资源池页面没有解释 **binpack / spread / mutex**，运维创建资源池时无法区分 | 页面只渲染原始枚举值 |
| 3 | 加速卡页面没有区分**整卡节点**与**vGPU 切分节点**，也没有区分卡容量与切片容量 | 卡型概览条与节点表混合展示同一个数字 |
| 4 | vGPU 节点上单个节点显示**节点数 3**，已分配/总计看起来像显存（如 96 / 49348） | `card_types` 把同一张卡列了三次；总计把 MiB、核数与切片数相加 |

### 1.1 数字错误的原因

Controller 发布 `accelerator.inventory` 快照：每节点一条，携带原始 Kubernetes 信号
（`labels`、`resources`、`gpus`、驱动/设备插件状态）。服务端把快照投影为加速卡缓存与
vGPU 成员缓存。

- **资源池成员**：快照的 `labels` 曾按 `accelerator.SelectableLabel` 过滤，只保留加速卡
  相关标签（`nvidia.com/gpu.product`、`go-taas.com/*` 等）。而资源池选择器可以是**任意**
  节点标签 —— 设计文档自己的例子就是 HAMi 的 `gpu=on` —— 于是选择器键在投影中缺失，
  `NodeCount` 什么也匹配不到。资源池是对的，投影丢掉了它的输入。
- **卡型行**：`accelerator.ClassifyResource` 用**前缀**匹配加速卡资源，
  `nvidia.com/gpu` 因此也匹配到 HAMi 的切片计量资源 `nvidia.com/gpumem`（MiB）与
  `nvidia.com/gpucores`（百分比）。一张物理卡产生三行"卡"，可分配量分别是 20 切片、
  49128 MiB、200 核。汇总把它们加成一个无意义的 49348，并把每个资源行当成一个节点
  （单节点计为 3）。
- **切片单位混淆**：在 HAMi 节点上，`nvidia.com/gpu` 是 **vGPU 切片**数
  （每卡 10 切片 × 2 卡 = 20），不是物理卡数（2）。物理卡只存在于 HAMi 注册注解
  （`hami.io/node-nvidia-register`）中，快照已将其作为每卡 `gpus` 携带。页面因此把切片
  当成 "GPU"，也没有可回退的物理卡事实。
- **把健康当成分配**：HAMi 解析器把 `health: false` 映射为 `allocated: true`，
  混淆了"卡不健康"与"卡已被占用"。

## 2. 目标与非目标

**目标**

- 资源池成员用运维配置的选择器匹配**每一个**节点标签：任意标签（HAMi 的 `gpu=on`、
  资源池标签、硬件标签）都能工作。
- 加速卡页面对展示的每个数字标明单位，并把整卡容量与 vGPU 切分容量分开；节点表标明
  节点模式。
- vGPU 节点报告**物理卡数**、**切片容量**与**去重后的节点数** —— 不再出现 MiB 或核数。
- 资源池页面在运维选择前解释 binpack / spread / mutex。

**非目标**

- 不改变 HAMi 调度器行为，也不改变服务申请切片的方式。
- 不做每卡切片归属：HAMi 发布的是节点级切片使用量，不告诉平台切片落在哪张卡，
  因此这里不推导卡级"已分配"。
- 不新增计量或配额维度（切片仍是容量遥测，遵循 vGPU 设计的 D7）。

## 3. 决策

| # | 决策 | 理由 |
| --- | --- | --- |
| D1 | 快照新增 `node_labels`，携带**全部**节点标签；原 `labels` 保留加速卡相关子集供节点详情页展示。成员匹配使用 `node_labels`，旧 Controller 快照缺少该字段时回退到 `labels`。 | 修复缺陷 1，同时不把详情页变成标签墙；混合版本滚动期间：旧 Controller → 新服务端仍匹配旧子集，新 Controller → 新服务端匹配全部。节点标签不是密钥，快照是集群内 MQ subject。 |
| D2 | `ClassifyResource` 只匹配**已知加速卡资源名**；切片计量资源（`nvidia.com/gpumem`、`nvidia.com/gpucores`、其 `-percentage` 形式及厂商等价资源）由 `SlicingResource` 识别，永不当作卡。 | 修复缺陷 4 的算术：一张卡不可能是 49128 MiB。设备插件的卡数是唯一的卡资源。 |
| D3 | 快照按节点携带 vGPU 投影：`vgpu_slicing`、`physical_cards`、`vgpu_slots_total`、`vgpu_slots_allocated`，以及由 HAMi 注册注解解析的每卡 `memory_mib` / `slots_total` / `mode`。`gpus_allocated`/`gpus_free` 仍是**可调度单位**：整卡节点为卡，vGPU 节点为切片。 | 用集群已有事实修复缺陷 4 的单位混乱，并给 UI 明确的模式，让它标注列而不是猜测。 |
| D4 | `CardTypeSummary` 按 `(vendor, card_type, vgpu_slicing)` 分组，统计**去重节点**，并以该行的可调度单位（卡或切片）给出 `total/allocated/free`，另带 `physical_cards`、`slots_total`、`slots_allocated`、`slots_free`。 | 修复缺陷 4 的节点数（一个节点计一）并让页面直接渲染两条概览，无需前端二次聚合。 |
| D5 | 加速卡页面渲染两条容量概览 —— **整卡**与 **vGPU 切分**；节点表新增模式列与单位感知容量；节点详情页展示每卡显存/切片数与节点切片使用量。 | 一次修复缺陷 3 与 4：运维能看出数字单位，也能看出哪些行是共享容量。 |
| D6 | 资源池表格上方与创建对话框展示三张策略说明卡（binpack / spread / mutex），复用存储后端页面的 `guide-grid` 组件；策略枚举本地化。 | 用现有模式修复缺陷 2（不引入新 UI 依赖），并让封闭枚举对运维可见。 |

## 4. 模块改动

### 4.1 Controller（`internal/controller`）

- `inventoryNode` 新增 `node_labels`、`vgpu_slicing`、`physical_cards`、
  `vgpu_slots_total`、`vgpu_slots_allocated`；`inventoryGPU` 新增 `memory_mib`、
  `slots_total`、`mode`、`healthy`。
- `nodeToInventory` 发布全部节点标签；对切片节点以 HAMi 注册注解作为卡的事实
  （卡数、每卡显存与切片数、模式），并以 `nvidia.com/gpu` 请求之和作为切片已用量
  （不超过切片总数）。卡健康时报告 `free`；不推导卡级分配（D3）。
- `hamiGPUs` 不再把 `health` 映射为 `allocated`。

### 4.2 加速卡服务（`services/accelerator`、`pkg/accelerator`）

- 领域模型与快照映射携带新的节点字段与每卡字段。
- `CardTypeSummary` 实现 D4，稳定排序保证同卡型的整卡行排在切片行之前。
- 加速卡 gRPC 投影暴露新字段（proto 只增不减）。

### 4.3 vGPU 服务（`services/vgpu`）

- 成员匹配读取 `node_labels`（回退 `labels`），任意运维选择器都能匹配。
  `TemplateAllocation` 报告已分配切片数，并按池的切片容量推导空闲切片容量
  （此前空闲恒为 0）；`Utilization` 用已分配切片显存除以池的切片总显存
  （此前总量从未累加，利用率恒为 0）。

### 4.4 控制台（`web`）

- `/admin/vgpu-pools`：三个策略的说明卡（D6）、过滤/表格/创建对话框中的策略本地化，
  以及"成员跟随任意节点标签"的选择器提示。
- `/admin/accelerators`：两条容量概览、模式列、单位感知的总计，以及解释切片单位的提示。
- `/admin/accelerators/:nodeId`：每卡显存/切片数/模式与节点切片使用量。
- `locales/{zh,en}.ts` 成对新增文案；未知枚举继续走 `tEnum` 回退。

### 4.5 Proto 与 API 文档

`proto/taas/accelerator/v1/accelerator.proto` 仅新增字段：
`AcceleratorNodeSummary.{vgpu_slicing,physical_cards,vgpu_slots_total,vgpu_slots_allocated}`、
`CardTypeSummary.{vgpu_slicing,physical_cards,slots_total,slots_allocated,slots_free}`、
`AcceleratorGPU.{memory_mib,slots_total,mode,healthy}`。不删除、不重编号，旧客户端保持可用。

## 5. UI 设计

### 5.1 `/admin/vgpu-pools` — 策略说明

```text
vGPU 资源池                                      [新建资源池]
基于 HAMi… 在小型推理任务间共享物理 GPU

┌──────────────────┐ ┌──────────────────┐ ┌──────────────────┐
│ binpack          │ │ spread           │ │ mutex            │
│ 填满一张卡再换   │ │ 切片分散到多卡   │ │ 一卡一切片：     │
│ 下一张           │ │ 多节点           │ │ 隔离最强         │
└──────────────────┘ └──────────────────┘ └──────────────────┘
[过滤] [搜索] [策略 ▾]
表格：名称 | 选择器 | 策略 | 模板 | 节点 | 分配 | 利用率
```

说明卡是提示性的：创建对话框的策略下拉旁重复同样的说明，让选择发生在被解释的地方。

### 5.2 `/admin/accelerators` — 两条容量概览

```text
加速卡                                     [更新于 12:00] [刷新]
整卡容量
  [厂商] 卡型 | 已分配/总计（卡） | 利用率 | 节点
vGPU 切分容量                                         （存在时才显示）
  [厂商] 卡型 | 节点 | 物理卡 | 已分配/总计（切片） | 空闲%
节点
  节点 | 厂商 | 模式（整卡 | vGPU 切分） | 卡型 |
  容量（卡或切片） | 驱动 | 设备插件 | 就绪 | 健康 | 更新
```

- 整卡概览：一个可调度单位就是一张卡，`已分配 / 总计` 以卡计。
- vGPU 概览：去重节点数、物理卡数作为上下文，容量数字是 `已分配切片 / 切片总数`，
  并附"共享资源、尽力隔离"提示。
- 节点表容量列在切片节点上显示 `2 / 20 切片`，在整卡节点上显示 `0 / 8 卡`，
  两者不会被当成同一单位比较。

### 5.3 `/admin/accelerators/:nodeId`

先显示模式横幅（整卡 | vGPU 切分）与节点切片使用量，再列出每张卡：序号、型号、显存 MiB、
切片数、模式、健康。资源行只列真正的卡资源。

## 6. 验收条件

| # | 验收条件 | 证据 |
| --- | --- | --- |
| AC1 | 选择器为任意节点标签（如 `gpu=on`）的资源池在下一次 inventory 快照后报告携带该标签的节点数；匹配不到的节点选择器报告 0。 | Controller 单测 + vGPU FVT |
| AC2 | 快照在 `node_labels` 中携带全部节点标签，节点详情接口的 `labels` 仍是加速卡相关子集。 | Controller 单测 |
| AC3 | HAMi 切片资源（`nvidia.com/gpumem`、`nvidia.com/gpucores`、`*-percentage`）不被识别为加速卡，永不出现在卡型与卡型总计中。 | 单测（`pkg/accelerator`） |
| AC4 | 携带 HAMi 注册注解、两张 4090 卡的节点：`card_types` 每种卡型只出现一次，`physical_cards = 2`，`vgpu_slots_total = 20`，`vgpu_slots_allocated` 等于 `nvidia.com/gpu` 请求之和，`vgpu_slicing = true`。 | Controller 单测 |
| AC5 | 该节点的卡型汇总为单条 vGPU 行：`node_count = 1`、`total = 20`、`allocated = 2`、`free = 18`、`physical_cards = 2`、`slots_total = 20`、`slots_allocated = 2`。 | 加速卡单测 + FVT |
| AC6 | 整卡节点保持 `vgpu_slicing = false`，卡数不受影响；其汇总行归入整卡组，节点数仍是去重节点数。 | 加速卡单测 + FVT |
| AC7 | vGPU 资源池页面渲染三张策略说明卡（binpack、spread、mutex），标题与正文本地化；过滤、表格、创建对话框中的策略枚举本地化。 | 控制台构建 + Nightwatch E2E |
| AC8 | 创建对话框提示成员跟随任意节点标签并预填平台默认值；选择器接受 `gpu` / `on`。 | Nightwatch E2E |
| AC9 | 加速卡页面渲染两条容量概览：整卡行与 vGPU 切片行不会混在同一张卡里；集群没有切片节点时 vGPU 概览隐藏。 | Nightwatch E2E |
| AC10 | 节点表容量列使用节点模式对应的单位（切片节点为「切片」，整卡节点为「卡」），模式列标明模式。 | Nightwatch E2E |
| AC11 | 节点详情页对 vGPU 节点展示每卡显存/切片数/模式以及节点切片使用量。 | Nightwatch E2E |
| AC12 | 中英两个 locale 都包含全部新增键；不渲染裸枚举键（未知值经 `tEnum`/`tOr` 回退）。 | `npm run check:locales` + 构建 |

## 7. 测试矩阵

| 层 | 测试 |
| --- | --- |
| `pkg/accelerator` 单测 | 资源分类（精确名、切片资源被拒绝）、HAMi 注解解析辅助函数 |
| `internal/controller` 单测 | HAMi 节点的节点 → 快照投影（标签、卡、切片、资源），整卡节点回归 |
| `services/accelerator` 单测 | 快照 → 缓存映射、卡型汇总分组/单位/去重节点数、整卡回归 |
| `services/vgpu` 单测 | 基于 `node_labels` 的成员匹配、模板分配与利用率算术 |
| `test/fvt` | vGPU 节点快照 → API 投影；`gpu=on` 建池 → `node_count = 1`；汇总以切片计；整卡回归 |
| `web` | `npm run build`；locale 对齐检查；Nightwatch `acceleratorInventory.js`、`vgpuSlicingPool.js` |
