package capability

import (
	"context"
	"fmt"
	"sync"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
)

// 相同的提交或写稿错误连续出现三次时停止。读取工作区不算修正。
func submissionGuard(cancel context.CancelCauseFunc) agentcore.ToolMiddleware {
	type failure struct {
		message string
		count   int
	}
	failures := make(map[string]failure)
	var mu sync.Mutex
	return func(ctx context.Context, call agentcore.ToolCall, next agentcore.ToolFunc) (agentcore.Result, error) {
		result, err := next(ctx, call)
		if err != nil {
			return result, err
		}
		switch call.Name {
		case prompt.ToolProposalSubmit, prompt.ToolVerdictSubmit, prompt.ToolWorkspaceReplaceBlock, prompt.ToolWorkspacePutChapter:
		default:
			return result, err
		}
		mu.Lock()
		defer mu.Unlock()
		if !result.IsError {
			delete(failures, call.Name)
			if call.Name == prompt.ToolWorkspacePutChapter || call.Name == prompt.ToolWorkspaceReplaceBlock {
				delete(failures, prompt.ToolWorkspacePutChapter)
				delete(failures, prompt.ToolWorkspaceReplaceBlock)
			}
			return result, nil
		}
		message := result.Text()
		f := failures[call.Name]
		if f.message != message {
			f = failure{message: message}
		}
		f.count++
		failures[call.Name] = f
		if f.count >= 3 {
			cancel(fmt.Errorf("%w：%s 连续 %d 次返回相同错误，已停止本次执行并保留工作区草稿：%s", model.ErrSubmissionBlocked, call.Name, f.count, message))
		}
		return result, nil
	}
}
