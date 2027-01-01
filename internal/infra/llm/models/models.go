package models

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/litellm"
	"github.com/voocel/litellm/provider"
	"github.com/voocel/litellm/retry"
)

// Retry 是模型调用唯一的重试策略（§6.2）：断网、域名解析失败、连接中断、限流、服务暂时
// 不可用这类暂时性失败，退避后重发同一次调用，间隔从 2 秒翻倍到 1 分钟，约三分钟内恢复
// 就接着写，不算任务失败；其余失败原样交给调用方。服务端给了 Retry-After 就按它等，上限
// 两分钟：Cloudflare 的源站故障（521–524，中转站常见）要求等 120 秒，上限低于它就一次
// 也不重试、立刻失败。合盖睡眠时计时随进程暂停，醒来接着等。
func Retry() retry.Policy {
	return retry.Policy{MaxAttempts: 8, InitialDelay: 2 * time.Second, MaxDelay: time.Minute, Multiplier: 2, MaxRetryAfter: 2 * time.Minute}
}

// Classify 给模型调用的失败标上类别（D76），文字不变：连不上、繁忙（重试已用尽）、拒绝
// （密钥、额度、模型名或接口不兼容，重试无用）。其余失败原样返回。
func Classify(err error) error {
	e, ok := errors.AsType[*litellm.Error](err)
	if !ok {
		return err
	}
	var code model.FailureCode
	switch {
	case e.Type == litellm.ErrorTypeNetwork || e.Type == litellm.ErrorTypeTimeout:
		code = model.FailureModelUnreachable
	case e.Type == litellm.ErrorTypeAuth || e.Type == litellm.ErrorTypeQuota || e.Type == litellm.ErrorTypeModel:
		code = model.FailureModelRefused
	case e.StatusCode == 400 && e.Type == litellm.ErrorTypeValidation && model.ChatToolGuidance(e.Message) != "":
		code = model.FailureModelRefused
	case e.Temporary:
		code = model.FailureModelBusy
	default:
		return err
	}
	return &model.Failure{Code: code, Err: err}
}

// ThinkingLevels 是全部思考强度，空串是自动（沿用模型默认）。某个模型可选的见 Levels。
var ThinkingLevels = []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}

// Levels 是 client 可选的思考强度：自动总在；关闭与各档强度要适配器发得出，未声明
// 能力的适配器不受限。哪些档位模型真接受仍由厂商决定。
func Levels(client *litellm.Client) []string {
	caps, known := client.Capabilities()
	if !known {
		return ThinkingLevels
	}
	levels := []string{""}
	for _, level := range ThinkingLevels[1:] {
		if level == "off" && caps.DisableThinking || level != "off" && caps.ThinkingEffort {
			levels = append(levels, level)
		}
	}
	return levels
}

// effective 是 level 在 client 上的生效值：发不出的档位退回自动。意图留在配置里，
// 换回支持的模型即恢复。
func effective(client *litellm.Client, level string) string {
	if !slices.Contains(Levels(client), level) {
		return ""
	}
	return level
}

type Config struct {
	Provider string
	API      string
	Model    string
	APIKey   string
	BaseURL  string
	// Thinking 是思考强度意图（空 = 沿用模型默认），见 ThinkingLevels；生效值按适配器折算。
	Thinking string
}

// Binding 是一次尝试实际使用的模型：实例、身份与生效的思考强度。Digest 是执行
// 配置摘要（不含密钥），记进尝试摘要供诊断比对不同尝试的配置。
type Binding struct {
	Provider string
	Model    string
	Thinking string
	Digest   string
	Chat     agentcore.Model
}

// Bindings 是运行时的整套模型绑定（D57）：默认一套，角色可覆盖。
type Bindings struct {
	Default Binding
	Roles   map[string]Binding
}

// ParentRole 指定未单独配置时跟随的角色，空串指全局默认。
func ParentRole(role string) string {
	if role == "reviser" {
		return "writer"
	}
	return ""
}

// ResolveRole 供配置显示和运行时共用。返回实际提供覆盖的角色，空串表示全局默认。
func ResolveRole[T any](roles map[string]T, role string) string {
	for ; role != ""; role = ParentRole(role) {
		if _, ok := roles[role]; ok {
			return role
		}
	}
	return ""
}

// For 取角色的生效绑定。
func (b Bindings) For(role string) Binding {
	if key := ResolveRole(b.Roles, role); key != "" {
		return b.Roles[key]
	}
	return b.Default
}

// Bind 按配置构建可执行的模型绑定。
func Bind(config Config) (Binding, error) {
	digest, err := config.Digest()
	if err != nil {
		return Binding{}, err
	}
	chat, err := New(config)
	if err != nil {
		return Binding{}, err
	}
	return Binding{Provider: config.Provider, Model: config.Model, Thinking: effective(chat.Client, config.Thinking), Digest: digest, Chat: chat}, nil
}

// Routed 返回按 cacheKey 路由提示缓存、按 sessionID 归属会话的模型。只设厂商
// 列出的选项：其余厂商拒绝不认识的选项。空值不设。
func (b Binding) Routed(cacheKey, sessionID string) agentcore.Model {
	chat := b.Chat
	caps, _ := chat.Client.Capabilities()
	options := maps.Clone(chat.Request.ProviderOptions)
	if options == nil {
		options = litellm.ProviderOptions{}
	}
	for key, value := range map[string]string{"prompt_cache_key": cacheKey, "session_id": sessionID} {
		if value == "" || !slices.Contains(caps.ProviderOptions, key) {
			continue
		}
		if err := options.Set(key, value); err != nil {
			panic(err) // 字符串总能编码
		}
	}
	chat.Request.ProviderOptions = options
	return chat
}

const requiredMaxTokens = 32000

// streamIdle 是流式响应的静默上限。连接挂住时（合盖睡眠后醒来、换网、中转卡死）模型调用
// 永远等不到数据，任务却因心跳照常续租、不会被回收，创作就停在那里。超过它按临时网络错误
// 失败，交给 Retry 重试；厂商读长提示词、思考时可能一阵不发数据，所以留足余量。
const streamIdle = 3 * time.Minute

func New(config Config) (agentcore.Model, error) {
	if strings.TrimSpace(config.Provider) == "" || strings.TrimSpace(config.Model) == "" {
		return agentcore.Model{}, fmt.Errorf("model provider and name are required: %w", model.ErrInvalid)
	}
	p, err := provider.New(adapter(config), provider.Config{APIKey: config.APIKey, BaseURL: config.BaseURL, API: config.API})
	if err != nil {
		return agentcore.Model{}, err
	}
	client, err := litellm.New(p, litellm.WithStreamIdleTimeout(streamIdle))
	if err != nil {
		return agentcore.Model{}, err
	}
	chat := agentcore.Model{Client: client, Request: litellm.Request{Model: config.Model, Thinking: thinking(effective(client, config.Thinking))}}
	// 必须带输出上限的厂商（如 Anthropic）用这个值；Claude 4 起的模型都接受，写一章绰绰有余。
	if caps, _ := client.Capabilities(); caps.MaxTokensRequired {
		chat.Request.MaxTokens = new(requiredMaxTokens)
	}
	return chat, nil
}

// adapter 是连接实际使用的 litellm 实现。用户只选格式；OpenAI 格式的连接指向官方地址、
// 或走 Responses 接口时按 OpenAI 官方接口说话，其余地址是中转、网关或自部署，按通用的
// Chat Completions（compat）说话：它们的思考放在 reasoning_content / reasoning 里，输出上限
// 用 max_tokens，官方实现都不认。
func adapter(config Config) string {
	if config.Provider != "openai" || config.API == "responses" || config.BaseURL == "" {
		return config.Provider
	}
	if u, err := url.Parse(config.BaseURL); err == nil && u.Hostname() == "api.openai.com" {
		return config.Provider
	}
	return "compat"
}

// thinking 是思考强度的请求设置；自动是 nil，沿用厂商默认。
func thinking(level string) *litellm.Thinking {
	switch level {
	case "":
		return nil
	case "off":
		return &litellm.Thinking{Disabled: true}
	}
	return &litellm.Thinking{Effort: level}
}

// ErrUnlisted 是连接的适配器列不出模型：界面改为直接输入模型 ID。
var ErrUnlisted = errors.New("this connection cannot list its models")

// List 列出这组凭据能用的模型（厂商给的顺序），顺带验证密钥：被拒绝时是认证错误。
// 不需要 Model。
func List(ctx context.Context, config Config) ([]litellm.ModelInfo, error) {
	p, err := provider.New(adapter(config), provider.Config{APIKey: config.APIKey, BaseURL: config.BaseURL, API: config.API})
	if err != nil {
		return nil, err
	}
	lister, ok := p.(litellm.ModelLister)
	if !ok {
		return nil, ErrUnlisted
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return lister.ListModels(ctx)
}

// Try 向模型发一句极短的对话，确认模型 ID 在这组凭据下真能用。请求与创作时同形（只换消息），
// 不另设输出上限：有的中转不认 max_tokens，试用不该因此失败。
func Try(ctx context.Context, config Config) error {
	chat, err := New(config)
	if err != nil {
		return err
	}
	request := chat.Request
	request.Messages = []litellm.Message{litellm.UserText("Reply with the single word: ok")}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err = chat.Client.Chat(ctx, request)
	return err
}

func (config Config) Digest() (string, error) {
	if strings.TrimSpace(config.Provider) == "" || strings.TrimSpace(config.Model) == "" {
		return "", fmt.Errorf("model provider and name are required: %w", model.ErrInvalid)
	}
	digest, err := model.DigestJSON(struct {
		Provider string `json:"provider"`
		API      string `json:"api,omitempty"`
		Model    string `json:"model"`
		BaseURL  string `json:"base_url,omitempty"`
		Thinking string `json:"thinking,omitempty"`
	}{
		Provider: config.Provider, API: config.API, Model: config.Model, BaseURL: config.BaseURL,
		Thinking: config.Thinking,
	})
	if err != nil {
		return "", fmt.Errorf("encode model config digest: %w", err)
	}
	return digest, nil
}
