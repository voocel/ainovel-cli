package prompt

import (
	"encoding/json"
	"fmt"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

const (
	ToolAuthorityRead         = "authority_read"
	ToolWorkspaceRead         = "workspace_read"
	ToolWorkspacePutChapter   = "workspace_put_chapter"
	ToolWorkspaceReplaceBlock = "workspace_replace_block"
	ToolWorkspacePutCandidate = "workspace_put_candidate"
	ToolWorkspacePutReview    = "workspace_put_review"
	ToolProposalSubmit        = "proposal_submit"
	ToolVerdictSubmit         = "verdict_submit"
)

// 正文段落写给读者，同时是工具参数里的 JSON 字符串：英文双引号既是排版错误，漏转义
// 还会让整章参数作废。
const proseTextSchema = `{"type":"string","description":"段落正文。对白与引语用中文引号“”（嵌套用‘’），不用英文双引号"}`

// 模型只说故事语言（D66）：章用章号，卷与故事弧用序号，实体用名称，事实用主体+谓词；
// 文档身份全部由宿主维护，下列 Schema 与 narrative 的类型逐字段对应。

// StoryReadSchema 是按章号、序号或名称回查故事内容的参数（narrative.Query）：Worker 的
// authority_read 与主编的 book_read 共用。
const StoryReadSchema = `{
	"type": "object",
	"properties": {
		"chapter": {"type": "integer", "minimum": 1, "description": "章号：返回该章大纲；已写的章附正文与来源于它的事实"},
		"arc": {"type": "integer", "minimum": 1, "description": "故事弧序号：返回该弧与其下各章大纲"},
		"volume": {"type": "integer", "minimum": 1, "description": "卷序号：返回该卷与其下各故事弧"},
		"entity": {"type": "string", "minLength": 1, "description": "实体名称或别名：返回该实体与它的事实（事件只给最近的）"}
	},
	"additionalProperties": false
}`

const authorityReadDescription = "回查上下文没有装入的故事内容（任务开始时的版本）：chapter、arc、volume、entity 四选一"

// 审阅发现只经 workspace_put_review 写入，裁定由宿主从记录里取（D60），
// 但最终仍过 ReviewVerdict.Validate，所以约束必须在写入这一侧讲清。
const reviewFindingSchema = `{
	"type": "object",
	"properties": {
		"chapter": {"type": "integer", "minimum": 1,
			"description": "章号，必须是本次审阅范围（任务的 chapters）之一；跨章问题挂到要改的那一章"},
		"severity": {"type": "string", "enum": ["blocking", "note"],
			"description": "blocking=必须修改的问题，违反的是任务 requirements 里的一项时用 requirement 填它的 id，其他问题不填；note=仅供参考的观察，禁止带 requirement。任务 reviewed 列出的章只作上下文，只有违反 requirements 才能记 blocking"},
		"note": {"type": "string", "description": "结论与依据"},
		"requirement": {"type": "string", "description": "仅 blocking 可用：逐字取自任务输入 requirements 的 id（不是问题类别），且该项在裁定 checks 中声明为 violated；任务没有 requirements 时不填"}
	},
	"required": ["chapter", "severity", "note"],
	"additionalProperties": false
}`

const editorResponsesSchema = `{
	"type":"array",
	"description":"仅收到 editor_feedback 后填写，按最近回执的 findings 顺序逐条作答。每项只填一种：new_quote 摘录修改后新增的连续原文，removed_quote 摘录已删除的旧原文，keep_reason 具体说明保留依据。只改 reason 或事实申报不算改正文。",
	"items":{"type":"object","additionalProperties":false,"properties":{
		"new_quote":{"type":"string"},
		"removed_quote":{"type":"string"},
		"keep_reason":{"type":"string"}
	}}
}`

const verdictSubmitSchema = `{
	"type": "object",
	"properties": {
		"review_key": {"type": "string", "minLength": 1, "description": "workspace_put_review 用过的 key"},
		"checks": {"type": "array",
			"description": "逐项声明任务输入 requirements 的核验结论，不多不少；任务没带 requirements 就省略本字段，不要自拟",
			"items": {"type": "object",
				"properties": {
					"id": {"type": "string", "description": "逐字取自任务输入的 requirements"},
					"status": {"type": "string", "enum": ["satisfied", "violated", "pending"],
						"description": "observation 项只可填 satisfied 或 pending。satisfied=本窗口正文已兑现；violated=被违反，审阅记录里必须有 blocking 发现用 requirement 链接它；pending=仅凭本窗口正文还无法判断（如尚未到期），settle 为 true 的项不得使用"},
					"note": {"type": "string", "description": "说明判断依据，区分已经发生与推测、计划"},
					"quote": {"type": "string", "description": "仅 require_quote 为 true 且判 satisfied 的项填写，其他项省略。逐字复制证明结论的单段连续正文短句。指定章的要求只引该章，不加外层引号、章号或省略号"}
				},
				"required": ["id", "status"],
				"additionalProperties": false}}
	},
	"required": ["review_key"],
	"additionalProperties": false
}`

// CapabilityDefinition 是内置故事能力的唯一静态定义。Operation Kind、Worker
// Profile、Prompt slots 与工具 Schema 在这里共同注册，调用层不再维护平行映射。
type CapabilityDefinition struct {
	OperationKinds []model.OperationKind
	Worker         WorkerProfile
}

// builtinCapabilities 是全部内置故事能力；结构由测试守护（每种任务只归一个 Worker，槽位、
// 工具都已登记）。
var builtinCapabilities = []CapabilityDefinition{
	{
		OperationKinds: []model.OperationKind{
			model.OperationDevelopPlan,
			model.OperationRevisePlan,
			model.OperationReviseCanon,
		},
		Worker: WorkerProfile{
			ID: "architect.design", Version: "1", ModelRole: "architect",
			PromptSlots: []Slot{SlotArchitectStoryDesign, SlotArchitectArcExpand},
			Tools: []ToolSchema{
				tool(ToolAuthorityRead, authorityReadDescription, StoryReadSchema),
				tool(ToolWorkspacePutCandidate, "仅保存规划笔记，不会提交。规划完成后直接调用 proposal_submit，传完整方案及 reason。", `{"type":"object","properties":{"key":{"type":"string"},"content":{"type":"object"}},"required":["key","content"],"additionalProperties":false}`),
				proposalTool(submission{redeclare: true, planning: true}),
			},
			StopCondition: "已提交合法的候选，或返回明确错误",
		},
	},
	{
		OperationKinds: []model.OperationKind{model.OperationWriteChapter},
		Worker: WorkerProfile{
			ID: "writer.compose", Version: "1", ModelRole: "writer",
			PromptSlots:   []Slot{SlotWriterChapterPlan, SlotWriterChapterDraft},
			Tools:         writerTools(submission{prose: true}),
			StopCondition: "章节工作稿通过本地校验并提交候选，或返回明确错误",
		},
	},
	{
		OperationKinds: []model.OperationKind{model.OperationRewriteChapter},
		Worker: WorkerProfile{
			ID: "writer.revise", Version: "1", ModelRole: "reviser",
			// 重写与新写共用写作标准，重写方法另成一段。
			PromptSlots: []Slot{SlotWriterChapterDraft, SlotWriterRewrite}, Tools: writerTools(submission{prose: true, redeclare: true}),
			StopCondition: "修订工作稿通过本地校验，并重申报本章全部既有事实（确认、更新或删除）后提交候选，或返回明确错误",
		},
	},
	{
		OperationKinds: []model.OperationKind{model.OperationReworkChapter},
		Worker: WorkerProfile{
			ID: "writer.rework", Version: "1", ModelRole: "reviser",
			// 返工与修订共用重写方法；只有返工能随正文改本章的章题、章纲与转折（D87、D92）。
			PromptSlots: []Slot{SlotWriterChapterDraft, SlotWriterRewrite}, Tools: writerTools(submission{prose: true, redeclare: true, outline: true}),
			StopCondition: "返工稿通过本地校验，并重申报本章全部既有事实（确认、更新或删除）与章题章纲后提交候选，或返回明确错误",
		},
	},
	{
		OperationKinds: []model.OperationKind{model.OperationReviewRange},
		Worker: WorkerProfile{
			ID: "editor.review", Version: "1", ModelRole: "editor",
			PromptSlots: []Slot{SlotEditorStoryReview, SlotEditorStyleReview},
			Tools: []ToolSchema{
				tool(ToolAuthorityRead, authorityReadDescription, StoryReadSchema),
				tool(ToolWorkspacePutReview, "把审阅记录写入当前任务工作区。findings 只记真正的问题；"+
					"先核对所有 requirements。每项违反都在此写一条 severity=blocking、requirement=对应 id 的发现。若发现遗漏，用同一个 key 重写完整 findings。已满足、待定只写在 verdict_submit 的 checks 里。",
					`{"type":"object","properties":{"key":{"type":"string"},`+
						`"findings":{"type":"array","items":`+reviewFindingSchema+`}},`+
						`"required":["key","findings"],"additionalProperties":false}`),
				tool(ToolVerdictSubmit, "提交审阅裁定：引用 workspace_put_review 写好的审阅记录。章节范围、发现与结论由宿主按任务和记录填入，记录里有 blocking 发现即未通过。"+
					"checks 须覆盖所有 requirements，包括 observation。每个 violated 的要求都要先用 workspace_put_review 保存带对应 requirement 的 blocking 发现。", verdictSubmitSchema),
			},
			StopCondition: "已提交覆盖请求范围的结构化裁定（verdict_submit），或返回明确错误",
		},
	},
}

func BuiltinCapabilities() []CapabilityDefinition { return builtinCapabilities }

func BuiltinCapability(kind model.OperationKind) (CapabilityDefinition, error) {
	for _, definition := range builtinCapabilities {
		for _, candidate := range definition.OperationKinds {
			if candidate == kind {
				return definition, nil
			}
		}
	}
	return CapabilityDefinition{}, fmt.Errorf("operation %s is not backed by a story capability: %w", kind, model.ErrInvalid)
}

func BuiltinWorkerProfile(id string) (WorkerProfile, error) {
	for _, definition := range builtinCapabilities {
		if definition.Worker.ID == id {
			return definition.Worker, nil
		}
	}
	return WorkerProfile{}, fmt.Errorf("worker profile %q does not exist: %w", id, model.ErrInvalid)
}

// writerTools 是写作类 Worker 的工具，can 是它能提交的内容。一次任务只写一章、只有一份
// 章节工作稿（D86），稿件键由宿主定，不做成模型参数（D60）。
func writerTools(can submission) []ToolSchema {
	return []ToolSchema{
		tool(ToolAuthorityRead, authorityReadDescription, StoryReadSchema),
		tool(ToolWorkspaceRead, "读取工作稿的段落编号、正文和字数。新章从空稿开始。改稿已备好原文，先读再用 workspace_replace_block 局部修改。replace_range 给出只改一段时替换后该段的字数区间。超长时先按 adjust 改一段，收到新回执再决定下一步。续跑保留已存草稿，按 changed_since 核对其后发生的修改。", `{"type":"object","properties":{},"additionalProperties":false}`),
		putChapterTool(),
		tool(ToolWorkspaceReplaceBlock, "按 block_id 替换整段，text 为空串表示删除该段。局部修改可给 original，此时只替换唯一匹配的原文。局部压缩时从 replace_range 选一段，按该段区间 [最少字数,最多字数] 重新概括整段，保留关键信息。不要重复原文。", `{"type":"object","properties":{"block_id":{"type":"string"},"original":{"type":"string","minLength":1},"text":`+proseTextSchema+`},"required":["block_id","text"],"additionalProperties":false}`),
		proposalTool(can),
	}
}

// putChapterTool 只收正文：章的身份（哪一章、署名）由宿主按任务确定，标题在章节计划上。
func putChapterTool() ToolSchema {
	return tool(ToolWorkspacePutChapter, `整篇覆盖工作稿。只传 {"chapter":{"blocks":[{"id":"p1","text":"第一段"},{"id":"p2","text":"第二段"}]}}。每个自然段一个对象，段号唯一。字数由宿主实测并返回，按 adjust 调整。`, mustSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"chapter": map[string]any{"type": "object", "properties": map[string]any{
				"blocks": map[string]any{"type": "array", "minItems": 1, "items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":   map[string]any{"type": "string", "description": "段落编号，本稿内唯一，按段修改时用"},
						"text": json.RawMessage(proseTextSchema),
					},
					"required": []string{"id", "text"}, "additionalProperties": false,
				}},
			}, "required": []string{"blocks"}, "additionalProperties": false},
		},
		"required": []string{"chapter"}, "additionalProperties": false,
	}))
}

const predicateDescription = "受控谓词，前缀决定种类：event.（事件，跨章只追加）、state.（状态）、relation.（关系，对象写进 value）、" +
	"rule.（世界规则）、foreshadow.（伏笔，命名具体线索）；前缀后用小写字母、数字、下划线"

// factSchema 是一条事实；来源章由宿主按任务填。
func factSchema() map[string]any {
	properties := map[string]any{
		"subject":   map[string]any{"type": "string", "description": "主体的名称或别名：已有实体，或本次 entities 里新建的"},
		"predicate": map[string]any{"type": "string", "description": predicateDescription},
		"value":     map[string]any{"type": "string", "description": "事实内容，一句客观陈述"},
		"effective_chapter": map[string]any{"type": "integer", "minimum": 1,
			"description": "只在插叙、回忆时填：状态在故事里生效的章号，缺省即来源章；生效位置不得早于现值，倒叙记为事件"},
		"resolved": map[string]any{"type": "boolean", "description": "只用于 foreshadow：回收伏笔时按同一主体+谓词提交 true"},
	}
	return map[string]any{"type": "object", "properties": properties, "required": []string{"subject", "predicate", "value"}, "additionalProperties": false}
}

func factRefSchema() map[string]any {
	properties := map[string]any{
		"subject":   map[string]any{"type": "string", "description": "主体的名称或别名"},
		"predicate": map[string]any{"type": "string"},
	}
	return map[string]any{"type": "object", "properties": properties, "required": []string{"subject", "predicate"}, "additionalProperties": false}
}

func entitiesSchema(description string) map[string]any {
	return map[string]any{"type": "array", "description": description,
		"items": map[string]any{"type": "object", "properties": map[string]any{
			"name":    map[string]any{"type": "string", "description": "本名，不得与其他实体的名称或别名相同"},
			"kind":    map[string]any{"type": "string", "enum": []string{"character", "location", "item", "organization"}},
			"aliases": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}, "required": []string{"name", "kind"}, "additionalProperties": false}}
}

// planLevel 是卷弧章的一层：提交字段名后缀、序号字段与上级。
type planLevel struct{ field, number, parent, parentName string }

var planLevels = []planLevel{{"volumes", "volume", "", ""}, {"arcs", "arc", "volume", "卷"}, {"chapters", "chapter", "arc", "故事弧"}}

// planSchemas 给出卷弧章的新增与修改两组条目（D99）：新增的内容字段全部必填，修改的只要
// 序号、其余省略即保持原值。契约写在 Schema 里，模型照着填就不会漏。
func planSchemas(properties map[string]any) {
	for _, level := range planLevels {
		properties["add_"+level.field] = planItems(level, true)
		properties["edit_"+level.field] = planItems(level, false)
	}
}

func planItems(level planLevel, add bool) map[string]any {
	text := func(description string) map[string]any {
		schema := map[string]any{"type": "string"}
		if add {
			schema["minLength"] = 1
		}
		if description != "" {
			schema["description"] = description
		}
		return schema
	}
	properties := map[string]any{
		level.number: map[string]any{"type": "integer", "minimum": 1},
		"title":      text(""),
		"summary":    text(""),
	}
	required := []string{level.number}
	if add {
		required = append(required, "title", "summary")
	}
	if level.parent != "" {
		description := "所属" + level.parentName + "序号"
		if !add {
			description = "给出即移到这个" + level.parentName + "下"
		}
		properties[level.parent] = map[string]any{"type": "integer", "minimum": 1, "description": description}
		if add {
			required = append(required, level.parent)
		}
	}
	switch level.number {
	case "chapter":
		properties["turn"] = text(turnDescription)
		properties["threads"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"},
			"description": "本章推进的长线（罗盘里长线的 name）：可以没有；修改时给出即整体替换，省略保持原样"}
		if add {
			required = append(required, "turn")
		}
	case "arc":
		finale := "标为终章弧：故事在这一弧结束，全书到此收官。只在故事真的到了终点时给出；它必须是最后一个故事弧，全书末章在它里面，还没作答的长线在它里面定下作答章"
		if !add {
			finale += "。给 false 撤掉终章标记，书要往后续写时用；省略保持原样"
		}
		properties["finale"] = map[string]any{"type": "boolean", "description": finale}
	}
	description := "修改已有的：按序号定位，只给要改的字段"
	if add {
		description = "新增：紧接现有总数连续编号，只能追加在末尾"
	}
	return map[string]any{"type": "array", "description": description, "items": map[string]any{
		"type": "object", "properties": properties, "required": required, "additionalProperties": false,
	}}
}

// turnDescription 是章的转折（D92）：每章一个硬进展，写手照它写成场景，审阅照它核对。
const turnDescription = "本章的转折：读完这一章，读者在它推进的长线上多知道了哪件具体的事，或局面变成了什么；写成一件会发生的事，不写气氛与感悟"

const compassSchema = `{"type":"object","description":"故事罗盘：故事要去哪里（长线另在 threads 里编辑），只有规划任务可写。给出的字段替换原值，省略的保持原样",` +
	`"properties":{"ending":{"type":"string","description":"终局方向：故事最终要回答的问题或抵达的状态。首次规划必须给出，之后有变化才给"},` +
	`"roadmap":{"type":"array","items":{"type":"string"},"description":"已规划内容之后的走向，按先后排列：接下来的故事弧、后面的大阶段，各写明处境与冲突。它是方向不是结构，写到时按已发生的故事修订；给出即整体替换，展开成蓝图的部分要从这里去掉"}},` +
	`"additionalProperties":false}`

// threadsSchema 是长线编辑（D91）：按 name 定位，已有的可改问题、写上作答章，新的要给问题。
func threadsSchema() map[string]any {
	return map[string]any{"type": "array",
		"description": "长线：全书在追问、终局要回答的几个大问题，可以分属不同的人物。它们与伏笔不同：伏笔是埋下待回收的具体线索。" +
			"按 name 定位：已有的可以改 question、写上 answer，没有的就是新立，要给 question；长线只能作答，不能删",
		"items": map[string]any{"type": "object", "properties": map[string]any{
			"name":     map[string]any{"type": "string", "description": "短名，章节的 threads 按它引用"},
			"question": map[string]any{"type": "string", "description": "这条长线追问的问题，一句话"},
			"answer":   map[string]any{"type": "integer", "minimum": 1, "description": "回答它的章号，须是已规划或这次规划的章：作答章还没规划到就先不写；已写成的章作答后不再改"},
		}, "required": []string{"name"}, "additionalProperties": false}}
}

// submission 是一种任务能提交的内容。prose 是写章任务：正文由宿主取本章工作稿装配；
// redeclare 公开确认与删除，只给要重申报已有事实的任务——写新章时本章还没有事实；planning
// 公开罗盘与卷弧章编辑；outline 要求重申报本章的章题、章纲与转折，只给返工（D87、D92）。
type submission struct{ prose, redeclare, planning, outline bool }

// proposalTool 按任务公开提交参数：没有合法用途的参数不出现，模型就不会误用。创作意图只装
// 用户的原话，AI 不写（D70）。
func proposalTool(can submission) ToolSchema {
	required := []string{"reason"}
	item := factSchema()
	facts := map[string]any{"type": "array", "items": item,
		"description": "只写本次新确立或改变的事实；其他章节的既有事实原样保留，不要重复提交"}
	properties := map[string]any{
		"reason":   map[string]any{"type": "string"},
		"entities": entitiesSchema("新登场的人物、地点、物品、组织；与已有实体同名即修改它（合并别名）"),
		"facts":    facts,
	}
	description := `把结果提交为候选，不直接修改作品。实体按名称、事实按主体+谓词定位：state/rule/foreshadow 的同一主体同一谓词就是同一事实，` +
		`再次提交即更新；事件与关系按来源章区分，同一章里同一主体的同一谓词只记一条。`
	if can.prose {
		description += `正文由宿主取本章工作稿的当前版本装配。事实的来源章由宿主填写，facts 每项不要传 chapter。逐一核对事实主体，新人物在同次请求里声明，例如 "entities":[{"name":"小何","kind":"character"}]。提交报错时更正参数后重发。`
	}
	if can.prose || can.redeclare {
		description += `写章或核验正文时，用 event.chapter_outcome 记下改变后续选择的结果。关键人物的认知变化用 event.knowledge_ 加话题短名（如 event.knowledge_key），同一人物同一话题沿用原谓词。以人物为主体，value 交代消息来源、内容和确信程度，包括误信、怀疑或推翻。只记正文有据的变化。`
	}
	if can.prose && !can.redeclare {
		facts["minItems"] = 1
		required = append(required, "facts")
	}
	if can.redeclare {
		item["properties"].(map[string]any)["action"] = map[string]any{
			"type": "string", "enum": []string{"set", "keep", "remove"},
			"description": "新增或更新选 set 并填写 value。原样保留选 keep，删除选 remove，后二者只给 action、subject、predicate。",
		}
		item["required"] = []string{"subject", "predicate", "action"}
		facts["description"] = "按 chapter_facts 或 pending_facts 逐条选一种操作，同一主体和谓词只能出现一次。来源章由宿主填入，省略 chapter。不要带入前文同名事实。"
		description += `重申报所改章节的全部既有事实。effective_chapter 只表示生效时间。`
	}
	if can.outline {
		properties["outline"] = map[string]any{"type": "object",
			"description": "重申报本章的章题、章纲与转折：照重写后的正文给出，返工改了本章写的事就改，没变就原样给出",
			"properties": map[string]any{
				"title":   map[string]any{"type": "string", "minLength": 1},
				"summary": map[string]any{"type": "string", "minLength": 1, "description": "一两句话说本章写了什么"},
				"turn":    map[string]any{"type": "string", "minLength": 1, "description": turnDescription},
			}, "required": []string{"title", "summary", "turn"}, "additionalProperties": false}
		required = append(required, "outline")
	}
	if can.planning {
		properties["compass"] = json.RawMessage(compassSchema)
		properties["threads"] = threadsSchema()
		planSchemas(properties)
		properties["add_chapters"].(map[string]any)["description"] = "新增的章：紧接现有总数连续编号。追加多少章由你按故事走向决定：至少一章，除非这次把已有的最后一个故事弧标为终章弧；任务有 fixed_chapters 时不超过它"
		description += `卷、故事弧、章的新增写进 add_volumes / add_arcs / add_chapters，紧接 story_context.totals 的现有总数连续编号，只能在末尾追加；` +
			`修改还没写的写进 edit_volumes / edit_arcs / edit_chapters，按已有序号定位；章不能删，已写的章不改。` +
			`蓝图只放展开到章的结构：新开的卷要有故事弧，新开的故事弧要有章，还没展开的打算写进 compass.roadmap。` +
			`长线（threads）至少一条，章节用 threads 引用它们。story_context.compass 里 planned 是已写章里最近一次安排，advanced 是审阅确认的最近进展，quiet 是此后未确认进展的章数，next 是下次安排。answer 是预定作答章，answered 才表示已确认作答。若安排未兑现，结合正文调整后续走向。`
	}
	return tool(ToolProposalSubmit, description, mustSchema(map[string]any{
		"type": "object", "properties": properties, "required": required, "additionalProperties": false,
	}))
}

func mustSchema(schema map[string]any) string {
	payload, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	return string(payload)
}

func tool(name, description, schema string) ToolSchema {
	return ToolSchema{Name: name, Description: description, InputSchema: json.RawMessage(schema)}
}
