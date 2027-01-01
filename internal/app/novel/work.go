package novel

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/creation"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// 以下把推导出的缺口装配成要驱动的 Operation：槽位 ID、种类、类型化输入与各落点文案。
// 规划任务的 ID 带上篇幅输入：固定章数变化后是新任务，不复用旧输入（D63）。

func planWork(run model.CreationRun, length Length, pending []string) creation.WorkItem {
	return creation.WorkItem{
		ID: runQuickID(run.ID, "plan", length.inputID()), Kind: model.OperationDevelopPlan,
		Input: model.DevelopPlanInput{
			FixedChapters: length.Fixed, PendingRequirements: pending,
			Goal: "设计开篇：故事罗盘写下终局方向（ending）、长线（threads：全书在追问、终局要回答的几个问题）与走向（roadmap：开篇之后的故事弧与后面的大阶段，各写明处境与冲突，按先后排列；它是方向，写到时按已发生的故事修订）；蓝图只放这次要写的：第一卷、它的第一个故事弧与这一弧的全部章节，这一弧多少章由你按故事走向决定，每章用 threads 标明它推进哪几条长线，用 turn 写明它的转折；为 pending_requirements 中的要求安排落点，指明了章的就落在那几章；" + length.planningGoal(),
		},
		Reasons: creation.WorkReasons{
			Start:   "规划开篇：定下终局方向与走向，展开第一个故事弧的章节",
			Done:    "故事蓝图已生效",
			Waiting: "故事蓝图已拟好，等你确认后继续",
			Failure: "故事蓝图这次没能完成",
			Stuck:   "蓝图已定稿但没有产出任何章节节点，需要人工检查规划",
		},
	}
}

// extendWork 是先审后扩（§6.3）：窗口意见与待兑现要求随扩窗输入进入下一段规划；扩窗以覆盖
// 末章的裁定为基线（D51），裁定失效则扩窗任务失效。已覆盖的末章作为全书结局写成时是续写（D63）。
func extendWork(run model.CreationRun, length Length, ledger reviewLedger, covered int, threads model.ThreadEvidence) creation.WorkItem {
	concluded := ledger.concluded(covered)
	goal := "展开下一个故事弧：已有章节保持不变，只在末尾追加；参照罗盘的走向（roadmap），按已发生的故事决定这一弧写什么，接在当前卷里，当前卷的阶段讲完了才开新卷，新开的卷与故事弧这次就写出它们的章节；这一弧多少章由你按故事走向决定；结合审阅意见调整后续走向，为 pending_requirements 中尚未兑现的要求安排落点；对照罗盘里各条长线停了几章（quiet）与下一次的安排（next）规划这一弧，新章用 threads 标明推进的长线、用 turn 写明转折，答案落在哪一章就给那条长线写上 answer，故事里出现新的长线就立起来；随后修订 roadmap：去掉这次展开的部分，按已发生的故事改写后面的走向；已有人物与事物的状态随章节正文记录，规划不改写；" + length.planningGoal()
	parts := []string{"plan", "extend", strconv.Itoa(covered), length.inputID()}
	start := fmt.Sprintf("扩展蓝图：前 %d 章已审完，展开下一个故事弧", covered)
	if concluded {
		goal += fmt.Sprintf("；第 %d 章已作为全书结局写成，这是续写：在这个结局之后开启新的篇章、接住已完成的故事，不重复收尾，并在 compass.ending 写下续写部分的终局方向", covered)
		parts = append(parts, "c")
		start = fmt.Sprintf("续写：第 %d 章已作为结局写成，在它之后展开新的篇章", covered)
	}
	return creation.WorkItem{
		ID: runQuickID(run.ID, parts...), Kind: model.OperationRevisePlan,
		Input: model.RevisePlanInput{
			Threads:       threads,
			FixedChapters: length.Fixed, ExistingChapters: covered,
			ReviewNotes: ledger.notes(covered), PendingRequirements: ledger.pending(covered),
			Basis: ledger.current[ledger.chapters[covered-1].ID].Verdict.Basis, Goal: goal,
		},
		Reasons: creation.WorkReasons{
			Start:   start,
			Done:    "后续章节的蓝图已生效",
			Waiting: "后续章节的蓝图已拟好，等你确认后继续",
			Failure: "后续章节的蓝图这次没能扩展完成",
			Stuck:   "蓝图扩展任务已结束但章节数没有增加，需要人工检查规划",
		},
	}
}

func writeWork(project projectdoc.Snapshot, run model.CreationRun, chapter chapterSlot, threads model.ThreadEvidence) creation.WorkItem {
	return creation.WorkItem{
		ID: runQuickID(run.ID, "chapter", chapter.plan.ID), Kind: model.OperationWriteChapter,
		Input: model.WriteChapterInput{
			Threads:       threads,
			ChapterPlanID: chapter.plan.ID, Directives: chapter.directives(project), Basis: chapter.basis(project),
			Goal: "只写 current_plan 对应的这一章。遵守 directives 和 milestones，章纲与用户指定时点冲突时，以用户要求为准。upcoming 留给后文，本章只铺垫。字数按 constraints 执行。一个自然段一个 block，分别编号，按实测回执的 adjust 修改。达到区间后连同事实变化提交候选。",
		},
		Reasons: creation.WorkReasons{
			Start:   "写" + chapter.label(),
			Done:    chapter.label() + "已入稿",
			Waiting: chapter.label() + "初稿完成，等你审阅后继续",
			Failure: chapter.label() + "这次没能写完",
			Stuck:   chapter.label() + "的任务已结束但正文缺失，需要人工检查",
		},
	}
}

// rewriteWork 按裁定重写一章；槽位绑定所依据裁定的 Revision。
func rewriteWork(project projectdoc.Snapshot, run model.CreationRun, chapter chapterSlot, findings []string, revision model.Revision) creation.WorkItem {
	return creation.WorkItem{
		ID: runQuickID(run.ID, "rewrite", chapter.chapterID, "r"+strconv.FormatInt(int64(revision), 10)), Kind: model.OperationRewriteChapter,
		Input: model.RewriteChapterInput{
			ChapterID: chapter.chapterID, ChapterPlanID: chapter.plan.ID,
			Findings: findings, Directives: chapter.directives(project), Basis: chapter.basis(project),
			Goal: "根据审阅意见重写本章：针对意见修改，不引入新的越界改动，与前后章节的衔接保持一致；重申报本章全部既有事实（确认、更新或删除）；严格满足 directives 列出的每条创作要求（用户原话），字数约束按 constraints 执行",
		},
		Reasons: creation.WorkReasons{
			Start:   fmt.Sprintf("按审阅意见重写%s：%d 条阻塞意见", chapter.label(), len(findings)),
			Done:    chapter.label() + "的重写稿已入稿",
			Waiting: chapter.label() + "已按审阅意见重写，等你过目后继续",
			Failure: chapter.label() + "按审阅意见重写失败",
			Stuck:   chapter.label() + "的重写已结束但审阅意见没有解决，需要人工检查",
		},
	}
}

// reworkWork 按返工要求重写一章（D78）：槽位绑定要求入账的最大 Revision，同一批要求只重写一次。
func reworkWork(project projectdoc.Snapshot, run model.CreationRun, chapter chapterSlot, rework Rework) creation.WorkItem {
	texts := make([]string, len(rework.Directives))
	for i, directive := range rework.Directives {
		texts[i] = directive.Text
	}
	return creation.WorkItem{
		ID: runQuickID(run.ID, "rework", chapter.chapterID, "r"+strconv.FormatInt(int64(rework.Revision), 10)), Kind: model.OperationReworkChapter,
		Input: model.ReworkChapterInput{
			ChapterID: chapter.chapterID, ChapterPlanID: chapter.plan.ID,
			Directives: chapter.directives(project), Basis: chapter.basis(project),
			Goal: "按用户的返工要求重写本章：directives 里 rework 为 true 的要求是用户对现有正文的意见，针对它修改，不引入新的越界改动，与前后章节的衔接保持一致；重申报本章全部既有事实（确认、更新或删除），以及本章的章题、章纲与转折（照重写后的正文，没变就原样给出）；严格满足 directives 列出的每条创作要求（用户原话），字数约束按 constraints 执行",
		},
		Reasons: creation.WorkReasons{
			Start:   "按你的要求重写" + chapter.label() + "：「" + strings.Join(texts, "」「") + "」",
			Done:    chapter.label() + "已按你的要求重写",
			Waiting: chapter.label() + "已按你的要求重写，等你过目后继续",
			Failure: chapter.label() + "按你的要求重写失败",
			Stuck:   chapter.label() + "的返工已结束但正文没有更新，需要人工检查",
		},
	}
}

// canonWork 核验一章的事实（D41）：正文改动后待核验，或这一章还没有入账。
func canonWork(run model.CreationRun, gap CanonGap) creation.WorkItem {
	reason := fmt.Sprintf("第 %d 章正文在事实入账后被修改，需要核验来源事实", gap.Number)
	start := fmt.Sprintf("核验第 %d 章的 %d 条事实：正文在事实入账后改过", gap.Number, len(gap.Pending))
	if len(gap.Pending) == 0 {
		reason = fmt.Sprintf("第 %d 章没有入账事实，需要补账", gap.Number)
		start = fmt.Sprintf("补记第 %d 章的事实：这一章还没有入账", gap.Number)
	}
	return creation.WorkItem{
		ID: runQuickID(run.ID, "canon", gap.ChapterID, "r"+strconv.FormatInt(int64(gap.Revision), 10)), Kind: model.OperationReviseCanon,
		Input: model.ReviseCanonInput{
			ChapterID: gap.ChapterID, FactIDs: gap.Pending, Reason: reason,
			Goal: "对照本章正文逐条核验 pending_facts 列出的事实，每条在 facts 中选择 keep、set 或 remove，并补记正文里新出现的关键事实，来源章就是本章",
		},
		Reasons: creation.WorkReasons{
			Start:   start,
			Done:    fmt.Sprintf("第 %d 章的事实已核验入账", gap.Number),
			Waiting: fmt.Sprintf("第 %d 章的事实核验已完成，等你确认后继续", gap.Number),
			Failure: fmt.Sprintf("第 %d 章的事实核验这次没能完成", gap.Number),
			Stuck:   fmt.Sprintf("第 %d 章的事实核验已结束但缺口仍在，需要人工检查", gap.Number),
		},
	}
}

// reviewWork 审阅闸门给出的窗口（D62）：要求以三态核验项投递，不走 directives；槽位绑定当前
// Revision 与输入摘要。
func reviewWork(project projectdoc.Snapshot, run model.CreationRun, ledger reviewLedger, step gateStep) (creation.WorkItem, error) {
	basis, err := ReviewBasis(project, step.review)
	if err != nil {
		return creation.WorkItem{}, err
	}
	requirements := ledger.window(step.review)
	// 上一份裁定判过满足、如今已不在要核验之列的要求（如已退役）不再提。
	satisfied := slices.DeleteFunc(slices.Clone(step.satisfied), func(id string) bool {
		return !slices.ContainsFunc(requirements, func(r model.Requirement) bool { return r.ID == id })
	})
	goal := "审阅本窗口正文：检查与上一章的衔接、窗口内的连续性与 Intent 方向，产出结构化裁定与发现；上一章正文只用于衔接检查，不在审阅范围；" +
		"每条 blocking 都由重写它所在的那一章来解决。字数看各章 words 实测值，合规的项只在 checks 判 satisfied，禁止记入 findings。仅 require_quote 项判 satisfied 时在 quote 逐字摘录正文的连续短句，在 note 解释依据。指定章的答案必须引用该章"
	if len(step.reviewed) > 0 {
		goal += "；reviewed 列出的章上一轮已审且正文未变，只作上下文：不再对它们记 blocking（违反 requirements 除外，但 satisfied 列出的要求上一轮已判满足，不再借它们阻塞），其中的问题记为 note；改动章与它们之间的矛盾记在改动章上"
	}
	if len(step.prior) > 0 {
		goal += "；逐条核对 prior_findings 列出的上一轮阻塞问题是否已解决，并检查改动有没有引入新问题"
	}
	if len(requirements) > 0 {
		goal += "；逐项核验 requirements：已兑现为 satisfied，被违反为 violated 并用阻塞发现链接，仅凭本窗口正文还无法判断为 pending；settle 为 true 的项必须给出 satisfied 或 violated"
		if slices.ContainsFunc(requirements, func(r model.Requirement) bool { return r.AnswerChapterID != "" }) {
			goal += "；长线作答要在指定章找到答案，只提起问题或预告答案不算，缺失时把阻塞意见落在指定章"
		}
		if slices.ContainsFunc(requirements, func(r model.Requirement) bool { return r.Observation }) {
			goal += "；observation 只核对指定章的正文，确有进展填 satisfied，未推进或证据不足填 pending，不得填 violated。章纲的安排本身不算证据"
		}
	}
	input := model.ReviewRangeInput{
		ChapterIDs: step.review, Requirements: requirements, Reviewed: step.reviewed, Satisfied: satisfied, PriorFindings: step.prior,
		Basis: basis, Goal: goal,
	}
	first, last := ledger.numbers[step.review[0]], ledger.numbers[step.review[len(step.review)-1]]
	window := fmt.Sprintf("第 %d–%d 章", first, last)
	if first == last {
		window = fmt.Sprintf("第 %d 章", first)
	}
	start := "审阅" + window + "：先审后写，问题不带到后面"
	if len(step.reviewed) > 0 || len(step.prior) > 0 {
		start = "复审" + window + "：核对上一轮的意见是否已解决"
	}
	if len(requirements) > 0 {
		start += fmt.Sprintf("，并核验 %d 项要求", len(requirements))
	}
	return creation.WorkItem{
		ID: reviewOperationID(run.ID, project.Revision, input), Kind: model.OperationReviewRange, Input: input,
		Reasons: creation.WorkReasons{
			Start:   start,
			Done:    window + "审阅完成",
			Waiting: "审阅在等你确认后继续",
			Failure: "审阅这次没能完成",
			Stuck:   "审阅已结束但窗口仍未通过或要求仍未兑现，需要人工检查",
		},
	}, nil
}

// ReviewBasis 是窗口审阅的证据基线（D62、D69）：只钉裁定所依据的输入——窗口与衔接章
// 的正文、窗口各章的计划节点（章在故事中的位置，要求作用域据此匹配）与 Intent，加每章
// 命中的要求作用域。实体、卷弧与 Canon 只是审阅上下文：它们随故事推进原地更新，钉住
// 会让一次别名追加废掉提到该角色的全部窗口；与正文的一致性归影响分析与事实核验（D41）。
func ReviewBasis(project projectdoc.Snapshot, chapters []string) (model.EvidenceBasis, error) {
	byID, plans := manuscriptsByID(project.Manuscript), model.IndexPlan(project.Plan)
	refs := []model.DocumentRef{{Kind: model.DocumentIntent, ID: model.SingletonDocumentID}}
	basis := model.EvidenceBasis{Scopes: make([]model.ScopeBasis, 0, len(chapters))}
	for _, id := range chapters {
		chapter, ok := byID[id]
		if !ok {
			return model.EvidenceBasis{}, fmt.Errorf("review chapter %q is not in the manuscript: %w", id, model.ErrInvalid)
		}
		refs = append(refs, manuscriptRef(id), model.DocumentRef{Kind: model.DocumentPlan, ID: chapter.PlanNodeID})
		basis.Scopes = append(basis.Scopes, directiveScope(project, directiveTarget(plans, chapter.Number, chapter.PlanNodeID)))
	}
	if seam := seamChapter(project, chapters); seam != "" {
		refs = append(refs, manuscriptRef(seam))
	}
	for _, ref := range refs {
		entry, ok := project.Index[ref.Key()]
		if !ok {
			return model.EvidenceBasis{}, fmt.Errorf("basis document %s is absent at revision %d: %w", ref.Key(), project.Revision, model.ErrInvalid)
		}
		basis.Documents = append(basis.Documents, model.DocumentBasis{Ref: ref, Revision: entry.Revision})
	}
	return basis.Normalize(), nil
}

// seamChapter 是窗口之前最近的已写正文：衔接检查用，与 derive 装配的"上一章"同一口径。
func seamChapter(project projectdoc.Snapshot, chapters []string) string {
	written := manuscriptsByPlanNode(project.Manuscript)
	seam := ""
	for _, plan := range model.ChapterPlansInOrder(project.Plan) {
		chapter, ok := written[plan.ID]
		if !ok {
			continue
		}
		if slices.Contains(chapters, chapter.ID) {
			return seam
		}
		seam = chapter.ID
	}
	return ""
}
