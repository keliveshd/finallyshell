package ai

// ProviderID is who provides the chat API. The catalog maps each to a
// wire style and a default base URL; the user may override both for any
// provider.
type ProviderID string

// The providers the catalog knows. The list mirrors Netcatty's catalog:
// the mainstream providers, the Chinese ones a Chinese SSH client's
// users are likely to have, and the local/gateway ones.
const (
	ProviderOpenAI     ProviderID = "openai"
	ProviderAnthropic  ProviderID = "anthropic"
	ProviderGoogle     ProviderID = "google"
	ProviderDeepSeek   ProviderID = "deepseek"
	ProviderKimi       ProviderID = "kimi"
	ProviderZhipu      ProviderID = "zhipu"
	ProviderDoubao     ProviderID = "doubao"
	ProviderQwen       ProviderID = "qwen"
	ProviderOllama     ProviderID = "ollama"
	ProviderOpenRouter ProviderID = "openrouter"
	ProviderCustom     ProviderID = "custom"
)

// ProviderStyle is the wire protocol a provider speaks. OpenAI-style
// and Anthropic-style APIs differ in message shape and streaming
// format; Google's Gemini uses its own message format.
type ProviderStyle string

const (
	StyleOpenAI    ProviderStyle = "openai"
	StyleAnthropic ProviderStyle = "anthropic"
	StyleGoogle    ProviderStyle = "google"
)

// Provider is one entry of the catalog.
type Provider struct {
	ID           ProviderID
	Name         string // display name, locale-agnostic
	Style        ProviderStyle
	BaseURL      string // default API base; "" for the provider's own default
	DefaultModel string
	// SupportsReasoning is whether the provider's chat API accepts a
	// "reasoningEffort" parameter. False for most; true for OpenAI o-series.
	SupportsReasoning bool
}

// Catalog is the list of providers, in the order the UI shows them.
var Catalog = []Provider{
	{ID: ProviderDeepSeek, Name: "DeepSeek", Style: StyleOpenAI, BaseURL: "https://api.deepseek.com/v1", DefaultModel: "deepseek-chat"},
	{ID: ProviderOpenAI, Name: "OpenAI", Style: StyleOpenAI, BaseURL: "https://api.openai.com/v1", DefaultModel: "gpt-4o-mini", SupportsReasoning: true},
	{ID: ProviderAnthropic, Name: "Anthropic", Style: StyleAnthropic, BaseURL: "https://api.anthropic.com/v1", DefaultModel: "claude-sonnet-4-20250514"},
	{ID: ProviderGoogle, Name: "Google Gemini", Style: StyleGoogle, BaseURL: "https://generativelanguage.googleapis.com/v1beta", DefaultModel: "gemini-2.0-flash"},
	{ID: ProviderKimi, Name: "Kimi (Moonshot)", Style: StyleOpenAI, BaseURL: "https://api.moonshot.cn/v1", DefaultModel: "moonshot-v1-8k"},
	{ID: ProviderZhipu, Name: "Zhipu GLM", Style: StyleOpenAI, BaseURL: "https://open.bigmodel.cn/api/paas/v4", DefaultModel: "glm-4-flash"},
	{ID: ProviderDoubao, Name: "Doubao (Volcengine)", Style: StyleOpenAI, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", DefaultModel: "doubao-pro-32k"},
	{ID: ProviderQwen, Name: "Qwen (DashScope)", Style: StyleOpenAI, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", DefaultModel: "qwen-plus"},
	{ID: ProviderOllama, Name: "Ollama (local)", Style: StyleOpenAI, BaseURL: "http://127.0.0.1:11434/v1", DefaultModel: "llama3.2"},
	{ID: ProviderOpenRouter, Name: "OpenRouter", Style: StyleOpenAI, BaseURL: "https://openrouter.ai/api/v1", DefaultModel: "openai/gpt-4o-mini"},
	{ID: ProviderCustom, Name: "Custom", Style: StyleOpenAI, BaseURL: "", DefaultModel: ""},
}

// Get returns the provider with the ID, or nil.
func Get(id ProviderID) *Provider {
	for i := range Catalog {
		if Catalog[i].ID == id {
			return &Catalog[i]
		}
	}
	return nil
}

// validStyle is whether the style is one the clients implement.
func validStyle(s ProviderStyle) bool {
	return s == StyleOpenAI || s == StyleAnthropic || s == StyleGoogle
}
