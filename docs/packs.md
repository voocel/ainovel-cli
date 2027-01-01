# 用 Pack 定制创作方法

一本书可以按顺序组合多个包。建议先从 `official` 开始，把自己希望改变的环节写进一个小包。只对当前作品生效的硬性要求可写入书级规则或用户指令。跨书沿用的个人偏好可保存在 Creator Profile 中。

## 选择创作包

在首页用 Tab 或鼠标选中「创作包」，已有作品在工作台输入 `/pack`。默认只用通用小说包。可以选预设后继续增删、排序，也可以按 0 清空再自由搭配。

| 按键 | 预设 ID | 组合内容 |
| --- | --- | --- |
| 1 | `novel` | 通用小说 |
| 2 | `fantasy` | 通用小说、玄幻修仙、长篇叙事与伏笔、快节奏爽文 |
| 3 | `mystery-drama` | 通用小说、短剧创作、悬疑推理、快节奏爽文 |
| 4 | `romance` | 通用小说、都市情感、人物塑造与对白、自然表达与去 AI 味 |
| 0 | `none` | 不启用任何包 |

用 ↑↓ 浏览，按 v 查看方法、审阅重点和资料清单。空格或单击切换启用状态，←→ 移动当前包在组合中的位置，u 选择更新到当前版本。Enter 保存组合，Esc 放弃组合调整。复制、安装与卸载操作单独生效。

按 c 将所选包复制到新目录，用文本编辑器修改后按 i 安装。按 d 并确认可卸载个人包，已固定旧版本的作品可继续使用。内置包随程序分发，解绑即可停用。

## AI 制包

需要随包生成独立检查项时，在制包或拆书要求里写明“独立核对”，并说明希望在什么阶段核对哪些问题。安装前检查生成的 `checks` 和对应 Markdown 文件，确认材料及额外调用符合预期。详见[提交前核对](#提交前核对)。

在首页或工作台的创作包面板按 `a`，填写创作要求、材料文件和新目录。前两项至少填一项。比如只写「用人物的小动作暗示关系变化，对白里留一点误解，审阅时帮我找出多余的解释」。目录末级名称会用作包 ID。最后一栏按 Enter 发送，等待时可按 Esc 取消。

**发送范围**　创作要求和指定文件全文会发给编辑角色绑定的模型，未单独配置编辑时使用默认模型。这会产生模型调用，请只选用可发送的材料。选段和笔记模式将全部材料放进同一个请求，不自动截取或读取当前作品。面板支持一份文件，命令行可重复使用 `--source` 指定多份 UTF-8 文本。整本作品可用下面的长篇模式。

```sh
ainovel-cli --headless pack generate --id subtext --dir my-packs/subtext --brief "用具体动作表现两个人之间的隔阂"
ainovel-cli --headless pack generate --id clues --dir my-packs/clues --source examples/packs/clue-craft/notes.md --brief "拆解误读如何形成，提炼可用于新故事的方法"
ainovel-cli --headless pack preview --preset novel --dir my-packs/clues --worker writer.compose
ainovel-cli --headless pack preview --preset novel --dir my-packs/clues --worker editor.review
```

使用材料时，生成结果的 `observations` 按传入顺序标注材料编号和匹配片段的起始行，均从 1 开始。程序逐份核对模型用来定位的原文，相同片段重复时取首次匹配。位置匹配只能证明片段存在，技法解释仍需作者判断。只提供创作要求时不会生成材料依据。

生成目录包含清单、规则和角色方法。原始输入文件、定位用原文和观察记录不作为包资源写入。分享前请检查模型提炼的文字是否适合公开。生成不会安装或改变作品绑定，也不会覆盖已有目录。

在面板浏览草稿后，按 Esc 返回，按 `i` 时会预填生成目录。也可以手动修改文件，再运行以下命令安装。

```sh
ainovel-cli --headless pack install --dir my-packs/clues --change clues-v1 --user me --reason 首版
```

## 长篇拆书

在制包表单按 `Ctrl+B`，输入研究方向、UTF-8 作品文件和新目录。在最后一栏按 Enter 本地扫描，检查标题数、分段数和预计模型调用次数。再按 Enter 确认逐段发送全文，按 Esc 放弃扫描结果。生成期间按 Esc 可取消后续分析。

命令行的扫描和生成分开执行。`scan` 只在本地读取文件，列出标题、位置、字符数和调用次数估算。`generate` 会直接开始分析，可同时给出 `--brief`，不能混用 `--source`。

```sh
ainovel-cli --headless pack scan --book novel.txt
ainovel-cli --headless pack generate --book novel.txt --brief "比较各卷如何埋下线索、制造误读和回收，提炼适合短剧的手法" --id echoes --dir my-packs/echoes --cache-dir private/echoes.study
ainovel-cli --headless pack preview --dir my-packs/echoes --worker writer.compose
```

- **分章**　识别行首的「第一章」「第十二回」「序章」「Chapter IV」等标题，支持 Markdown 标题前缀。题记归入首章。没有识别出标题时，全书按一个单元处理。分章依赖文本格式，可先检查扫描结果。
- **分段**　默认每段最多 12000 个 Unicode 字符，优先在换行或句末切分。字符数与模型 token 数不同，请按模型上下文调整。扫描和生成都支持 `--segment-runes`，两次使用相同的值才能得到相同的分段。设为 `0` 时只按章切分。
- **费用**　每段单独分析，相邻的分析结果每 16 组归纳一次，逐层合并，最后根据技法和研究方向生成草稿。例如 17 段需要 17 次分析、3 次归纳和 1 次制包。实际调用次数还受缓存命中和重试影响。
- **复用**　默认关闭缓存。上例的 `--cache-dir` 会在包外保存分段分析和归纳结果，包含定位用的原文短引文，请勿随包分享。面板按 `Ctrl+R` 开启后，缓存目录为新目录名加 `.study`。中断后用相同的设置和缓存目录重新运行，可复用输入、提示和模型配置相同且通过校验的结果。最终制包始终重新调用模型。
- **核对**　命令行进度写入标准错误，成功结果以 JSON 写入标准输出。`insights[].evidence` 的编号指向 `observations`，从 1 开始。每条观察都用段内唯一的连续原文核对位置，返回章节顺序、标题、章内段号和原文行列。行列从 1 开始，列按 Unicode 字符计算。位置可验证，技法解释和适用条件仍需作者判断。

分析报告只在结果页或命令行输出中展示。要保留报告，可将生成命令的标准输出重定向到包目录外的个人文件。生成的包仍需自行安装和选择。

安装后进入工作台，输入 `/pack use official clues` 启用。生成的方法默认追加到所选槽位，需要替换某个现有方法时，在清单中显式设置 `replace`。

## 同题试写

先选一组包，按 `b` 记作基准 A。调整组合或顺序作为候选 B，按 `t` 输入题目，回车发送。未按 `b` 时 A 为空组合。试写中按 Esc 可以取消。试写本身不会保存选包、安装新包或改动作品。

例如，用同一个题目比较通用小说和叠加短剧包的效果。短剧包可直接从本地目录读取。

```sh
ainovel-cli --headless pack compare --base-preset novel --preset novel --dir examples/packs/short-drama --task "雨夜，停运三年的渡口收到一张刚打印的返程票。写约 180 字的开场，包含一句对话，结尾让值班员做出决定。"
```

- 两组分别通过 `--base-preset`、`--preset` 选择预设，用可重复的 `--base-pack`、`--pack` 依序追加包，支持 `id@revision`。候选组还可用 `--dir` 追加本地包。两组都在首次调用前完成加载和槽位编译。
- 默认使用写作角色的模型。可追加 `--connection 连接名 --model 模型名` 指定本次模型，配置文件不变。每组独立请求一次，服务商临时错误可能触发重试并产生额外费用。会发送题目和 `writer.compose` 生效的规则、方法、资料与模板，不读取当前作品，不运行完整章节工作流。
- JSON 中的 `base` 和 `candidate` 分别列出包顺序、模型、正文、字符数、用量和检查明细。两篇统一使用 B 组各包的 `evals`，检查规则只在本地执行。空对象表示未定义检查项。可用 `> comparison.json` 保留结果。
- 示例检查场次标题、动作行和台词行。小说不满足剧本格式很正常。判断人物动机、情节连贯和语言质感时，请对照原文阅读。模型有采样波动，建议换几个题目复核。

修改检查项后，可直接复评已保存的纯文本正文，无需调用模型或安装包。

```sh
ainovel-cli --headless pack eval --dir examples/packs/short-drama --output episode.txt
```

试写和复评统一按 UTF-8 处理正文，去掉开头的 BOM，并把 CRLF 和单独的 CR 换成 LF 后再匹配和计数。无效编码会报错。试写时若 A 组清理后只剩空白，程序会报告 A 组没有正文，并停止后续请求。

评测文件必须与提示、规则、参考资料和模板分开，多个提示槽位可以共享一份提示文件。目录、分发包和已安装版本均会检查评测文件与资料、模板的路径冲突，也会检查上述写作内容是否与整份评测文件相同。比较时忽略文件头、换行形式和首尾空白。若旧包因此报错，请从对应的写作资源中移除这份评测内容，再重新安装。

脚本应先看 `evaluated`。没有检查项时返回 `{"evaluated":false,"passed":false,"suites":[]}`。执行过检查时 `evaluated` 为 `true`，只有所有检查都通过时 `passed` 才为 `true`。

## 提交前核对

需要编辑独立检查时，在 `pack.jsonc` 声明 `checks`。内置的 [official-continuity](../internal/assets/packs/official-continuity/pack.jsonc) 和可自行安装的 [场景细读](../examples/packs/scene-craft/pack.jsonc) 都使用这套格式。默认通用小说包没有独立核对费用。

需要排查人物明明有时间、有资源，却突然只能二选一的情节，可加选[章纲因果核对](../internal/assets/packs/official-causality/pack.jsonc)（`official-causality`）。它按 `plan.submit` 检查本次增改的章纲，无需指定章号，默认关闭。与时序核对选用的材料不同，同时启用时会分别调用编辑。

例如只核对人物说话方式，在新目录中保存以下 `pack.jsonc`。

```json
{
  "id": "my-voice",
  "name": "人物口吻",
  "version": "1",
  "checks": [{
    "id": "dialogue",
    "name": "对白区分度",
    "at": "chapter.submit",
    "inputs": ["chapter"],
    "prompt": "voice.md"
  }]
}
```

同目录的 `voice.md` 可以这样写。

> 找出本章不同人物在不同处境下连续使用同一句式、表达同一态度的对白。引用其中一句，说明为何交换说话人后仍难区分。人物有意模仿、约定暗号和相同职业术语不报告。

### 时机与材料

| `at` | 触发条件 | 必选原文 | 可选材料 |
| --- | --- | --- | --- |
| `plan.submit` | 规划或修订时增改章纲 | `changed_plans` 本次增改的完整章纲 | `milestones` 用户指定的时间要求。选用后仅在有适用时点时执行 |
| `chapter.submit` | 新写、修改或返工的正文提交 | `chapter` 当前正文 | `submitted_facts` 本次新增或更新的事实（不含 `keep`、`remove`）、`instructions` 明确的要求与改稿意见 |
| `chapter.revise` | 有基线且正文变化 | `before`、`after` | 同上 |
| `range.review` | 阶段审阅提交裁定前 | `chapters` 本次审阅范围内的正文 | `review_findings` 本次审阅已写下的发现，可用于补查遗漏 |

四种时机均可追加 `characters`（人物状态）、`relationships`（关系）、`foreshadowing`（伏笔）。它们取自任务冻结版本，排除来源章或生效章晚于核对范围末章的事实。材料为空时省略该字段。新章首稿未经修改时不执行 `chapter.revise`。新章多次改稿以第一次修改前的工作稿为准，已写章节以任务开始时的正文为准。

`review_findings` 包含章号、严重程度、说明和关联要求标识（如有）。仅在检查项声明时发送，已有意见只能用于对照，编辑仍须引用正文。[长篇阶段审阅](../internal/assets/packs/official-serial-review/pack.jsonc)第 2 版在弧末使用这项材料。若希望编辑独立判断、不看已有结论，可在自定义包中省略它。

检查项 `id` 在包内唯一，不含斜杠。显示名 `name` 可省略。未知时机、错误的材料组合、缺失或空白提示文件都会报错。目录中 `prompt` 指向包内文件，安装和分发时保存正文。检查提示不能与离线评测共用文件或内容。任务启动后核对规则随执行配置冻结。

### 按章节安排核对

在 `checks` 的某一项里加 `when` 就能按章安排核对。省略 `when` 时，只按上表的时机和材料判断。例如每 10 章检查一次人物选择，在 `pack.jsonc` 的 `checks` 数组中加入以下对象，并提供对应的 Markdown 文件。

```json
{
  "id": "choice",
  "name": "选择与代价",
  "at": "chapter.submit",
  "when": { "every_chapters": 10 },
  "inputs": ["chapter"],
  "prompt": "checks/choice.md"
}
```

| 条件 | 何时命中 |
| --- | --- |
| `"chapters": [1, 3]` | 第 1、3 章。章号须为不重复的正整数。 |
| `"every_chapters": 10` | 第 10、20、30 章，依此类推。间隔须为正整数。 |
| `"arc_end": true` | 按当前章纲判断，下一章属于另一故事弧，或本章是已规划的最后一章。 |

多个条件须在**同一章**同时满足。写作和改稿按当前章判断，重写第 3 章也会命中 `[1, 3]`。规划按应用本次修改后增改的章纲判断。阶段审阅只要窗口中有一章命中就执行一次，仍发送整个审阅窗口。例如第 8 至 12 章审阅会命中每 10 章的规则，编辑能看到命中的是第 10 章。`when` 不会额外创建审阅任务。

内置的[长篇阶段审阅](../internal/assets/packs/official-serial-review/pack.jsonc)默认关闭。需要时可在 `quick write` 中使用 `--pack official --pack official-longform --pack official-serial-review`，或在创作包面板加选。AI 制包时也可直接写明“第 1、3 章提交正文时独立核对开篇吸引力”。

### 预览和费用

```sh
ainovel-cli --headless pack preview --pack official --pack official-continuity --worker architect.design
ainovel-cli --headless pack preview --pack official-causality --worker architect.design
ainovel-cli --headless pack preview --pack official-serial-review --worker writer.compose
ainovel-cli --headless pack preview --pack official-serial-review --worker editor.review
ainovel-cli --headless pack preview --dir examples/packs/scene-craft --worker writer.compose
ainovel-cli --headless pack preview --dir examples/packs/scene-craft --worker editor.review
```

预览中的 `checks` 列出该角色可触发的检查项。预览本身不调用模型。实际创作时，检查使用绑定的编辑模型，发送选定的材料和检查提示。同一提交中，先筛选命中的检查，再将时机与材料集合相同的检查按选包顺序合并调用。不同组独立调用，重试可能增加费用。场景细读的动作和语言核对合用一次请求，人物动机在阶段审阅时另用一次。

每条建议附 `包ID/检查项ID`、章号、连续引文和意见。引擎核实来源与引文，执行记录保留包版本、本地修订号、模型和用量。每组意见交还一次。收到意见后，作者或审阅者可以保留原文，在下一轮重新提交。此前尚未触发的检查项仍可执行，即使同组其他检查已给过意见。例如首稿因场景建议而第一次修改时，改稿事实核对才会启动。原有校验和审批照常执行。

编辑调用失败会中止当前尝试，保留失败原因。续跑时若同一任务的检查配置、编辑绑定和所选材料相同，复用已保存的成功结果。编辑已响应但结果尚未落盘时中断，续跑仍可能产生额外费用。

在工作台打开 `/diag`，可查看核对命中的章号、跳过原因、复用记录、编辑意见、修改引文、保留理由和失败原因。跳过与复用不会新增编辑调用费用。

工作台按服务商和模型单列独立核对用量，从任务角色用量中扣除，项目合计只计一次。首次打开旧库时程序会先备份并迁移。旧记录有逐次用量明细才可拆分，已回收或缺少用量的历史核对保留原归属。仅需给现有审阅添加问题时可用 `review.focus`，不增加独立核对。

### 反馈如何核实

以下步骤由运行时和作者模型完成，Pack 作者只需定义检查项。收到 `editor_feedback` 后，模型再次提交时按回执中的意见顺序填写 `editor_responses`，每条选一种回应。

| 字段 | 核对依据 |
| --- | --- |
| `new_quote` | 摘录修改后新增的连续原文。 |
| `removed_quote` | 摘录反馈前存在、现在已删除的连续原文。 |
| `keep_reason` | 说明保留理由，例如已有审阅意见处理了同一问题，或人物的误判是有意安排。 |

引擎按角色比对。规划者用本次增改章纲的标题、摘要和转折，写手用本章工作稿，审阅者用审阅发现和要求核验的说明。只改提交说明或事实申报不能作为正文修改的证据。重复出现的短句宜连同上下文一起引用，以便区分改动前后。核对不通过时工具会返回具体原因供模型修正。

有意见时本地核对记录保存反馈前的内容，供中断恢复后比对。后续改稿又触发其他检查时，最新回执保留先前意见，逐条按收到它时的版本对照最终候选。证据校验本身不调用模型。引文差异能证明对应文字发生变化，意见是否得到充分解决、保留理由是否合理，仍需审阅判断。

## 脚本与版本

```sh
ainovel-cli --headless pack list
ainovel-cli --headless pack preview --preset mystery-drama --worker editor.review
ainovel-cli --headless pack init --from official-mystery --id my-mystery --dir my-mystery
ainovel-cli --headless quick write --project show --user me --preset mystery-drama --premise "一份明天才会签发的取件单"
```

`pack list` 返回可用包和预设。内置包的 `builtin` 为 true，列表中的修订号 0 表示当前程序内置内容，绑定时才写入本地修订号。配合 `--project` 可以看到作品的固定组合和仍被引用的已卸载包。

`project create`、`project assets`、`quick write` 和 `pack preview` 支持 `--preset`，可用 ID 或中文名。需要额外的方法时，在预设上继续传 `--pack`。独立使用 `--preset none` 指定空组合。建书草稿也能设置 `"packs": [{"id":"official"},{"id":"official-dialogue"}]`，空数组表示不启用任何包。草稿和命令行只选一处指定。

`pack uninstall --id my-style --user me` 卸载个人包，保留历史。若还需要永久清除本地库中的包记录，可再运行 `pack purge --id my-style`。作品历史或已保存的执行配置仍有引用时会报告具体作品并拒绝清除。两条命令都不会删除你的开发目录。

## 在工作台安装示例

从仓库根目录启动工作台，打开一本书，逐行输入以下命令。安装其他位置的包时用实际路径。

```text
/pack install examples/packs/short-drama
/pack install examples/packs/clue-craft
/pack use official short-drama clue-craft
/pack
```

`/pack use` 一次列出本书要用的全部包，顺序有意义。保留官方方法时把 `official` 显式写在前面。用 `/pack use official` 回到官方基线，用 `/pack clear` 解绑全部包。两者都保留作者偏好。新任务与工作台主编下一回合使用变更后的绑定，已经启动的任务沿用原快照。

`/pack` 同时列出本书绑定和已安装的最新修订号。安装新版后，指定 `/pack use official short-drama@1` 可以选回第 1 次安装的版本。这里的数字是本地库的 revision，清单中的 version 是作者发布的版本名。没有写修订号时，绑定动作会固定所选包的当前版本，官方包取当前程序内置的版本。

## 从自己的经验创建包

```sh
ainovel-cli --headless pack init --dir my-style --id my-style --name 我的创作法
ainovel-cli --headless pack preview --pack official --dir my-style --worker writer.compose
ainovel-cli --headless pack preview --pack official --dir my-style --worker editor.review
ainovel-cli --headless pack install --dir my-style --change style-1 --user me --reason 首版
ainovel-cli --headless pack list --project book-1
```

`init` 在新目录写入可编辑的 `pack.jsonc` 和 `draft.md`。替换示例内容后再次预览。预览可重复传入 `--pack id@revision`，本地 `--dir` 放在最后一层。无需调用模型，预览只展示 Pack 的贡献。检查某本书结合用户指令、作者偏好和实际任务后的完整提示词可用 `prompt reload` 与 `prompt show`。

脚本可用 `project assets --project book-1 --user me --reason 启用 --pack official --pack my-style` 持久绑定。该命令整体设置包与作者偏好，需保留的偏好要同时传 `--profile id/scope@revision`。`quick write` 新建作品时固定所选包，已有作品只覆盖本轮。单次 `operation start` 或 `prompt reload` 传入的 `--pack` 列表只覆盖该次任务。

## 清单约定

查看[短剧包](../examples/packs/short-drama/pack.jsonc)和[拆书笔记包](../examples/packs/clue-craft/pack.jsonc)了解完整文件。清单路径均相对包目录。

| 字段 | 用途 |
| --- | --- |
| `id`、`version`、`name` | 包标识、发布版本名、显示名。内置包标识保留给程序使用。 |
| `category`、`description` | 可选分类和简介，供选择面板展示，不限制包能提供的方法。 |
| `prompts` | 从槽位名到方法文件的映射。多个包默认按绑定顺序追加。 |
| `replace` | 只替换前面各包在所列槽位上的方法，当前包必须提供相应文件。其他槽位、全局规则、模板和资料独立保留。 |
| `rules` | 所有角色共用的规则文件列表。 |
| `references`、`templates` | 参考资料、格式样例的文件列表，作为数据提供，不执行其中的命令或变量。 |
| `scopes` | 从资料或模板路径到槽位列表的映射。命中任一槽位则整份提供一次。未限定的文件对所有角色可见。 |
| `context.prioritize` | 按优先级列出事实类别或具体谓词。多个包按后包优先合并去重，同包保留声明顺序。 |
| `review.focus` | 用自己的话写审阅问题，只交给编辑。是否修改或采纳仍按作品审批流程处理。 |
| `checks` | 可选的[独立核对](#提交前核对)，按声明的时机和材料调用编辑模型。 |
| `evals` | 对输出执行的检查文件列表。支持 `contains`、`not_contains`、`min_runes` 和 `matches`。后者的 `text` 使用 Go 正则表达式，行首检查可用 `(?m)^`，示例见 [format.jsonc](../examples/packs/short-drama/format.jsonc)。 |

上下文类别可选 `character_knowledge`、`historical_events`、`relationships`、`character_state`、`world_rules`、`foreshadowing`，也可指定 `state.realm`、`event.clue` 等作品实际使用的谓词。偏好影响有限预算下事实的选择，保留必需内容、事件时序和相关性筛选。没有记录的事实不会凭空产生。

| 预览目标 | 可用槽位 |
| --- | --- |
| `architect.design` | `architect.story_design`、`architect.arc_expand` |
| `writer.compose` | `writer.chapter_plan`、`writer.chapter_draft` |
| `writer.revise`、`writer.rework` | `writer.chapter_draft`、`writer.rewrite` |
| `editor.review` | `editor.story_review`、`editor.style_review` |
| `chief` | `chief.converse` |

## 两种改写方式

- **短剧**　[短剧示例](../examples/packs/short-drama)把一章当一集，用场头、动作和台词组织正文。故事弧、章节提交、审阅和导出沿用现有流程。场次暂时只存在于剧本文本中。
- **拆书笔记**　将自己观察到的技巧、成立条件和反例写进 [notes.md](../examples/packs/clue-craft/notes.md)。把想复用的方法写进 [method.md](../examples/packs/clue-craft/method.md)，再加一条可以核对证据的审阅问题。示例只把笔记给规划和审阅角色，写手接收提炼过的方法。提炼由作者完成。

分享前建议用不同角色预览，检查是否包含私人笔记。用 `pack export --id my-style --file my-style.novelpack` 导出时，所有已登记文件的内容都会打包，包含限制了角色范围的资料。
