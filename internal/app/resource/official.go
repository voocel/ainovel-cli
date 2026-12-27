package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/change"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	packloader "github.com/voocel/ainovel-cli/internal/infra/capability/pack"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

// OfficialPackID 是新书默认的通用包。
const OfficialPackID = "official"

type PackSources = map[string]fs.FS

// Official 让随二进制发布的官方包以普通 Pack 的身份进入权威存储（D65）：
// 清单、校验、版本与启用全部沿用用户 Pack 的机制，只有来源是编译期嵌入。
type Official struct {
	store   *store.Store
	changes *change.Engine
	sources PackSources
}

func NewOfficial(authorityStore *store.Store, changes *change.Engine, sources PackSources) *Official {
	return &Official{store: authorityStore, changes: changes, sources: sources}
}

func (o *Official) builtin(id string) bool { _, ok := o.sources[id]; return ok }

// PinPacks 固定所选版本，内置包按需同步，显式修订号只读取原始版本。
func (o *Official) PinPacks(ctx context.Context, refs []model.ProjectPackRef, user string, at time.Time) ([]model.ProjectPackRef, error) {
	result := make([]model.ProjectPackRef, 0, len(refs))
	for _, ref := range refs {
		if ref.Revision == model.InitialRevision && o.builtin(ref.ID) {
			pinned, err := o.ensure(ctx, ref.ID, user, at)
			if err != nil {
				return nil, err
			}
			result = append(result, pinned)
			continue
		}
		p, err := LoadPack(ctx, o.store, ref)
		if err != nil {
			return nil, fmt.Errorf("resolve pack %q: %w", ref.ID, err)
		}
		result = append(result, model.ProjectPackRef{ID: ref.ID, Revision: p.Revision})
	}
	if len(result) > 0 {
		if err := (model.ProjectAssetRefs{Packs: result}).Validate(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (o *Official) DefaultPacks() []model.ProjectPackRef {
	return []model.ProjectPackRef{{ID: OfficialPackID}}
}

// ensure 返回内容与内置官方包一致的版本：库里当前版本相同就复用，否则以触发它的
// 用户提交新版本。已固定旧版本的作品不受影响（D31）。
func (o *Official) ensure(ctx context.Context, id, userID string, at time.Time) (model.ProjectPackRef, error) {
	loaded, err := o.load(id)
	if err != nil {
		return model.ProjectPackRef{}, err
	}
	content, err := json.Marshal(loaded.Manifest)
	if err != nil {
		return model.ProjectPackRef{}, fmt.Errorf("encode official pack: %w", err)
	}
	target := model.AuthorityTarget{Kind: model.AuthorityPack, ID: id}
	base, err := currentRevision(ctx, o.store, target)
	if err != nil {
		return model.ProjectPackRef{}, err
	}
	if base > model.InitialRevision {
		current, err := o.store.GetDocument(ctx, target, model.DocumentRef{Kind: model.DocumentPack, ID: id}, base)
		if err != nil {
			return model.ProjectPackRef{}, err
		}
		if bytes.Equal(current.Content, content) {
			return model.ProjectPackRef{ID: id, Revision: base}, nil
		}
	}
	// 提案 ID 绑定基线与内容：同一次同步重入幂等，换回旧内容也会生成新版本。
	changeID := fmt.Sprintf("pack:%s:r%d:%s", id, base, loaded.Digest)
	committed, err := commitPack(ctx, o.changes, target, base, content, changeID, userID, "同步官方内置包 v"+loaded.Manifest.Version, at)
	if err != nil {
		return model.ProjectPackRef{}, err
	}
	return model.ProjectPackRef{ID: id, Revision: committed.NewRevision}, nil
}

func (o *Official) load(id string) (packloader.Loaded, error) {
	loaded, err := packloader.LoadFS(o.sources[id])
	if err != nil {
		return packloader.Loaded{}, fmt.Errorf("load official pack: %w", err)
	}
	if loaded.Manifest.ID != id {
		return packloader.Loaded{}, fmt.Errorf("official pack declares id %q: %w", loaded.Manifest.ID, model.ErrInvalid)
	}
	if err := validateSlots(loaded.Manifest); err != nil {
		return packloader.Loaded{}, err
	}
	return loaded, nil
}
