# ainovel-cli v1 使用指南

[开始创作](../README.md#快速开始) · [模型设置](#模型设置) · [写作要求](#写作要求) · [命令行写作](#命令行写作) · [成品导出](#成品导出) · [备份与升级](#备份与升级)

## 模型设置

首次启动时按向导配置一个模型，所有角色就可以共用它。以后可从首页「模型设置」调整连接，在工作台输入 `/model` 切换模型和推理强度。

配置保存在 `~/.ainovel/settings.json`，程序只从这个文件读取模型配置。文件中包含密钥，请勿分享或提交到仓库。

连接名称可以自定义：顶层 `provider` 引用 `providers` 中的连接，连接的 `type` 指定协议（如 `openai`），`api` 选择 OpenAI 的 `chat` 或 `responses` 接口。每个连接保存自己的密钥、地址和模型列表，参见 [配置示例](../settings.example.json)。

| 角色 | 用途 | 默认使用 |
| --- | --- | --- |
| `architect` | 规划大纲 | 全局模型 |
| `writer` | 写初稿 | 全局模型 |
| `reviser` | 自动修订、按要求重写 | 写手的连接、模型和推理强度 |
| `editor` | 审阅、AI 制包 | 全局模型 |
| `chief` | 主编对话、改稿建议 | 全局模型 |

下文用 `ainovel-cli` 表示已安装的程序。在仓库根目录可用 `go run ./cmd/ainovel-cli` 替换它。先运行 `model list`，把示例中的连接名和模型名换成自己的。

```bash
ainovel-cli --headless model list
ainovel-cli --headless model use --role writer --connection my-proxy writing-model
ainovel-cli --headless model use --role reviser --connection my-proxy revision-model
ainovel-cli --headless model use --role editor --connection review-proxy review-model
ainovel-cli --headless model
```

用 `ainovel-cli --headless model use --role reviser --inherit` 恢复跟随写手。同一服务商的两个模型如需不同 API，可分别配置两个连接。

## 写作要求

### 章长

新书可在创作要求里单独写一句 `每章约1200字。`。快速写作和工作台开书会把这句话记录为全书字数要求，沿用 `target_words` 的 ±10% 范围。按正文各段的 Unicode 字符数累计，含标点和段内空白，不含标题。支持阿拉伯数字的“每章 N 字”“每章约 N 字”“每章 N 字左右”。更复杂的范围请用 `project directive add` 设置。可以用 `project directive retire` 退役，续跑不会重新创建。

### 伏笔与揭晓时机

固定章数时，规划到最后一章由程序标记终章弧。创作要求中的“第三章必须…”“第七章之前…”“第十章才…”等明确时点会随适用章节进入写作和审阅。“第七章之前”“第七章才”会让程序在动笔写第七章前先审完前六章。

建议将不同的时间约定分句写。例如“第三章让她第一次取得寄存单。第七章之前哥哥不能知道寄存单的存在。第十章才揭开钥匙的用途。终章必须交代柜子里有什么、哥哥隐瞒的原因，并让她付出代价。”规划会看到未过期的约定，写手会看到本章要求和下一个指定事件。终章示例中的两个问题和一个后果会分别核验，判定满足时每项都须提供终章原文。工作台的章节要求也能查看这些约定。

目前按中文句式识别明确章号、终章、结尾等时点。用“交代”“回答”“说明”等引出的顿号列表可拆项。“第二十五章才揭开圆孔的用途，必须用它验证证词”会分别核对用途和验证动作。自由表达仍保留在原始意图中，程序无法保证完整提取所有隐含约定。可用[长篇回归样题](product/v1-product-longform-quality.md#8-长篇回归样题)复查改稿前后的效果。

每次审阅都会对照原始要求，长线作答和终章的通过依据须引用指定章正文。程序验证引句出处，语义判断由审阅模型完成。提交受阻会进入 `waiting_user`，可查明原因后重新执行原命令。续跑保留草稿和错误，不再重放受阻的对话。

### 审稿与返工

在工作台输入 `/view` 查看选中章或全书的创作依据。按 `F1`、`F2`、`F3` 可在对话、正文、活动之间切换。正文预览和待确认的候选稿都不会直接出现在导出文件里。

- 选择「里程碑确认」，AI 会先让你看蓝图和每个新故事弧，章节自动写。
- 选择「逐章确认」，蓝图和每章稿件都要通过后才生效。
- 修改设定与已写章节冲突时，可以重写受影响的章节、只让新设定影响后文，或放弃本次修改。

自动修订次数用完仍有用户要求未满足时，可运行 `ainovel-cli --headless creation advise --id <run-id>`。主编使用该版本绑定的 Pack 通用规则、`chief.converse` 方法和 Creator Profile，对照该章正文、章纲、要求和未解决的阻塞意见，给出原文证据与修改建议。结果包含项目版本、模型和本次用量。命令不会修改作品、接受稿件或续跑。其他等待原因直接返回运行状态，无需调用模型。

## 命令行写作

完成模型设置后，可以用 `--headless` 在脚本里创作。下面的命令创建一本四章小说。为每本书选一个独立的 `--project`，同一本书续写时保持这个 ID。

```sh
ainovel-cli --headless quick write --project book-1 --user user-1 --chapters 4 --premise "一个失忆的邮差替亡者送完最后一封信"
```

| 用途 | 参数或操作 |
| --- | --- |
| 让 AI 决定何时收官 | 新书省略 `--chapters`。续跑时省略则沿用上一轮设定 |
| 分段审读 | 加 `--pause-after arc` 或 `--pause-after volume`，跨入下一弧或下一卷前暂停 |
| 审读后继续 | 重新运行原命令。省略 `--pause-after` 沿用上次设置，显式传 `off` 关闭 |
| 完本后续写 | 去掉 `--chapters 4`，加 `--extend` 撤回收官，让 AI 决定再写多少。工作台中可直接跟主编说「接着写」 |
| 使用另一份作品库 | 在 `--headless` 之前加 `--db <路径>` |
| 查看全部命令 | `ainovel-cli --headless help` |

成功输出只展示作品 revision 和章节进度，不暴露 Proposal/ChangeSet 内部术语。若模型、工具、约束检查或版本发生真实错误，命令会明确失败，已落盘 Operation 与 Workspace 可供检查和恢复。

## 成品导出

在作品工作台输入 `/export <路径>`，路径以 `.txt` 或 `.epub` 结尾。导出只包含当前工作台版本的已确认正文，不包含候选稿、工作区草稿或流式预览；尚未写完也可导出已有章节。

```sh
ainovel-cli --headless project export --project book-1 --format txt --file ./book.txt
ainovel-cli --headless project export --project book-1 --format epub --file ./book.epub --title "亡者来信" --author "作者"
```

TXT 使用 UTF-8 编码；EPUB 包含书名、署名（可选）、目录和按章号排列的正文。书名默认使用创作意图，可通过 `--title` 指定。`--revision` 可选历史版本，`--from` / `--to` 可选章节范围，保留原章号。输出目录须已存在，默认拒绝覆盖已有文件；命令行显式指定 `--overwrite` 才替换。写入成功后才发布文件，失败不会留下半成品或损坏旧文件。

不指定 `--format` 时，`project export` 继续向标准输出导出 JSON 工程投影，用于编辑和重新导入。

## 编辑和重新导入

以下命令片段都以 `ainovel-cli --headless` 开头。操作历史版本前先[备份作品库](#备份与升级)。

1. `project export --project book-1 > book-1.jsonc`
2. 用户修改大纲、Canon、正文或 Ownership，同时保留 `project_id` 与 `base_revision`。
3. `project import --semantic --file book-1.jsonc --proposal edit-1 --user user-1 --reason "调整第三卷结局"`
4. `proposal show --id edit-1` 查看结构与语义影响；冲突时用 `proposal resolve --strategy rewrite_affected|reinterpret_future|abandon` 明确选择。
5. `proposal approve --id edit-1 --user user-1` 提交新 Revision；需要撤销时用 `project revert` 生成反向提案。

## 创作包与个人偏好

**自定义创作方法**　首页选择「创作包」，或在工作台输入 `/pack`。内置包可以自由组合，默认只用通用小说包。按 3 试选悬疑短剧，按 v 查看内容，按 c 复制成个人包。脚本可用 `ainovel-cli --headless pack preview --preset mystery-drama` 预览。详见[创作包指南](packs.md)和[拆书笔记示例](../examples/packs/clue-craft)。

**提交前核对**　需要约束揭晓时机或防止压缩时丢失证词，可在现有组合中加选「时序与改稿核对」包。例如在 `quick write` 中使用 `--pack official --pack official-longform --pack official-continuity`。命中条件时会额外调用编辑模型，发送相关章纲或改稿前后正文。默认关闭。也可以用 `checks` 和 Markdown 定义自己的检查，参见[场景细读示例](../examples/packs/scene-craft)与[启用和费用](packs.md#提交前核对)。

**章纲因果核对**　加选 `official-causality` 后，编辑在增改章纲时核对关键选择，检查资源、时间和人物动机。默认关闭，命中时额外调用编辑模型。工作台 `/diag` 可查看[修改引文与保留理由](packs.md#反馈如何核实)。

**长篇阶段审阅**　加选 `official-serial-review` 后，编辑在第 1、3 章检查开篇，每 10 章核对人物选择与代价，在覆盖故事弧末章的审阅中对照已有审阅意见，补查尚未兑现的承诺。默认关闭，命中时额外调用编辑模型。也可在自己的 Pack 中[按章节安排核对](packs.md#按章节安排核对)。

**AI 制包**　在创作包面板按 `a`，输入希望达到的效果，或选择 UTF-8 阅读笔记、作品选段。生成时会将要求和所选文件全文发送给编辑模型，结果保存为可编辑的本地草稿。核对后再安装、启用。命令行用法见[从笔记提炼创作方法](packs.md#ai-制包)。

**长篇拆书**　在制包表单按 `Ctrl+B`，填写作品路径和新目录。第一次回车在本地扫描，确认分段和预计调用次数后，再次回车逐段发送。可用 `Ctrl+R` 开启分析缓存，结果页可从全书技法追溯到原文位置。命令行可先运行 `ainovel-cli --headless pack scan --book novel.txt`，详见[长篇拆书](packs.md#长篇拆书)。

**同题试写**　在创作包面板按 `b` 记下基准组合，调整选包或顺序后按 `t`，输入一道题目。同一个写作模型分别生成两份正文，按候选组合的检查项逐项核对。也可在安装前[对比本地草稿](packs.md#同题试写)。

### 打包分享

在仓库根目录安装[竖屏短剧示例](../examples/packs/short-drama)，再把它导出成一个文件。分享前请检查包里登记的模板和参考资料，这些文件也会一并打包。

```sh
ainovel-cli --headless pack install --dir examples/packs/short-drama --change drama-v1 --user me --reason "安装竖屏短剧"
ainovel-cli --headless pack export --id short-drama --file drama.novelpack
```

接收方可运行 `ainovel-cli --headless pack install --file drama.novelpack --change import-drama --user me --reason "导入竖屏短剧"`。安装后，运行 `ainovel-cli --headless pack eval --id short-drama --output episode.txt` 即可用包内的 JSONC 规则检查已有剧本的场头、动作和台词格式。

URL 下载最多等待 1 分钟，大小限制为 16 MiB（按解压后的响应体计算）；本地归档不受下载限制。URL 安装可加 `--sha256 <64 位十六进制摘要>`，在解码和安装前校验下载文件的 SHA256；未提供时不校验文件摘要。该摘要可用 `shasum -a 256 style.novelpack` 获取，与安装结果中表示 Pack 内容身份的 `digest` 不同。

### 个人偏好

用 `profile learn --project <book> --from <revision> --to <revision>` 比较实际改稿，`profile candidates` 查看候选，`profile confirm` 确认跨书复用的规则。

`quick write --creator-profile <id>@<scope>` 建书时会固定所选偏好的版本，续写与主编建议自动沿用。已有作品上显式指定的偏好只用于本轮写作，长期调整请使用 `project assets`。

## 备份与升级

作品库 `~/.ainovel/ainovel.db` 连同同名的 `-wal`、`-shm` 文件和 `ainovel.db.artifacts/` 目录是一套，备份要一起拷：

- 退出程序后整套复制最稳；程序开着时，用 `sqlite3 ~/.ainovel/ainovel.db "VACUUM INTO '/备份路径/ainovel.db'"` 得到一份一致的库，再复制 `.artifacts` 目录。
- 不要把作品库放进同步盘、在两台电脑上同时打开：日志文件会被同步得前后不一致，库可能损坏。
- 升级：v1.0.0 起，新版程序打开旧库时自动升级，升级前在旁边留一份 `ainovel.db.v<旧版本>.bak`；库比程序新时拒绝打开，提示升级程序。

从 v0 升级：v1 不读取 v0 的配置与作品，首次启动重新设置一次模型即可。`~/.ainovel` 下 v0 留下的 `config.json`、`config.example.jsonc`、`models-cache.json`、`last-error.log`、`rules/`、`style/` 与 v1 互不影响，不再使用 v0 可以删除；v0 的作品在当时启动目录的 `output/` 里。

## 开发参考

[架构设计](v1-architecture-plan.md) · [产品计划](product/v1-product-plan.md) · [上下文分层](v1-context-layers-rfc.md)

在仓库根目录运行 `go build ./cmd/ainovel-cli` 构建，运行 `go test ./...` 验证。若本机使用 `go.work` 联调其他模块，可设置 `GOWORK=off` 按 CI 的依赖版本验证。

### 任务与提示词

精细创作先用 `creation start` 展开 Goal 与 RunStrategy，再在内容类 `operation start` 上通过 `--run` 归属同一运行；`quick write` 只是自动完成这两步并持续驱动相同 Coordinator。`creation strategy` 可在运行中途调整每章自动修订预算（每章连续自动重写的上限，调高即给出余量）；某章预算用尽时，只按审阅标准没改好的标记在章上接着写，违反你的要求的落 waiting_user，照常续跑仍会停在那里，接受现状或记一条返工要求后继续；每次规划展开多少章由规划模型自己决定。

`operation start` 会冻结 Project Revision、Worker Profile、工具 Schema、Prompt、Pack、Creator Profile 与审批策略。每次执行开始时按角色读取当时的模型绑定。可用 `prompt diff` 比较两个 Execution Profile。

安装 Pack 或保存 Creator Profile 后，可用 `project assets` 把确认过的版本固定到作品；之后的新 Operation 会自动装配，也可在 `operation start`、`prompt reload` 或 `quick write` 上显式覆盖。书级创作规则用 `project overlay` 维护；用户创作要求用 `project directive add|retire|list` 维护（`--scope` 定范围、`--text` 保留原话、`--target-words` 等给出可校验的字数约束），命中的要求随任务进入写作与审阅，否决理由也会自动入账为该章要求。`prompt reload` 只编译并保存新的 Execution Profile，便于先执行 `show / sources / lint / diff`；它不会修改任何已存在的 Operation。旧任务要使用新配置时执行 `operation restart --from <old> --id <new>`，旧 Workspace 会显式播种到新任务。

### 提交与恢复

Canon 事实使用受控 `kind` 与 predicate namespace；`new_value` 是当前事实，正式 Proposal 修改已有事实必须携带匹配基线的 `old_value`。AI 提交工具允许省略旧值，由程序从任务冻结的 Revision 补齐；不变的事实通过 `confirm_canon` 按 ID 明确确认，不再要求模型重抄原文。显式提供的旧值仍须精确匹配，标点也不能改动。AI Writer 提交正文时仍须在同一个 Proposal 中提交各章 Canon Delta，用户导入投影同样依据基线补齐旧值。

同一次执行中，`proposal_submit` 或 `verdict_submit` 连续三次返回相同错误时，会以 `submission_blocked` 停止本次执行、保留工作区并记录原始原因；协调器转入等待用户，不再自动重开同一失败。中间成功读取资料或编辑草稿不会清零提交错误次数，不同错误或成功提交会重置计数。该保护不替代创作运行的自动修订预算，也不放宽提交校验。外部结果未知（`result_unknown`）同样不自动重开，需用户明确决定。

宿主已知的事实不做成模型参数（D60）：审阅裁定只通过 `review_key` 引用已保存的问题列表，章节范围取自任务输入、发现取自记录当前版本，由宿主装配完整裁定；意图核验与阻塞问题仍执行原有严格校验。章节、审阅记录、候选等工作稿整篇写入时不带版本前提，只有按块编辑（`workspace_replace_block`）需要传入刚读到的版本。

写作与审阅在提交校验通过、工具结果落盘后正常结束模型循环，再由 Operation Engine 完成权威提交；不再额外请求模型输出结束语。提交校验失败仍允许模型修正，落盘失败则明确报错。恢复时复用已保存的对话与草稿，历史消息用量不计入新一次执行。

### 模块边界

```text
internal/
├── domain/       创作领域模型、变更与执行机制、目标推进、上下文推导
├── app/          小说、作品、资源、任务、审批、主编和工作台用例
├── infra/        SQLite、工作区、模型运行时、Prompt/Pack、活动和配置适配
├── entry/        TUI 与 headless 入口
├── bootstrap/    静态装配具名组件，不承载业务或转发方法
└── archtest/     包依赖与架构契约检查
```

`domain/model` 同时承载通用协议与当前创作内容类型；这是创作应用的领域内核，不是纯通用媒体框架。`domain/change`、`domain/operation`、`domain/creation` 自己声明所需的持久化接口，由 `infra/store` 实现；推进驱动通过任务接口调用 `app/task` 装配的执行能力，不反向依赖应用包。新增功能按领域规则、应用用例、外部适配各自归属，具体边界以架构文档 §11–12 为准。

硬约束：

- Authority 的唯一写入口是 Change Engine。
- Agent 只能写所属 Operation Workspace，正式候选必须提交 Proposal。
- AI 直接修改 locked 内容不能自动批准。
- AI 正文遇到 locked/guided 约束时，独立语义合规检查只有返回 `pass` 才能自动提交；`conflict / uncertain / unavailable` 均进入用户确认。
- Prompt、Pack、Profile 和模型配置不会在运行中偷偷替换。
- v1 不引入 v0 实现，也不读取或复用 v0 运行数据。
- 不吞错、不伪造成功、不提供静默回退。

`custom` 审批枚举已保留，但当前没有可验证的策略契约，因此启动时会明确拒绝；不会把它偷偷当成 `auto` 或 `manual`。首版可直接使用 `auto / milestone / manual`。
