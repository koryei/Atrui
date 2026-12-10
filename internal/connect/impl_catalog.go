package connect

func catalog() []Provider {
	return []Provider{
		{
			Kind: AgentRun, Name: "AgentRun Cloud",
			Blurb:   "Paste one or more AgentRun API keys. Pay per run, with a hard spending cap.",
			UsesKey: true, DefaultAddress: "https://api.agentrun.ai/v2",
		},
		{
			Kind: OpenAISubscription, Name: "ChatGPT subscription (Codex)",
			Blurb:   "Use your ChatGPT plan through the Codex program. No API key needed.",
			Program: "codex",
		},
		{
			Kind: OpenAIKey, Name: "OpenAI API key",
			Blurb:   "Pay per use with a key from platform.openai.com.",
			UsesKey: true, AsksModel: true, DefaultAddress: "https://api.openai.com/v1", DefaultModel: "gpt-4.1",
		},
		{
			Kind: ClaudeSubscription, Name: "Claude subscription (Claude Code)",
			Blurb:   "Use your Claude plan through Claude Code. No API key needed.",
			Program: "claude",
		},
		{
			Kind: VibeSubscription, Name: "Mistral Vibe subscription",
			Blurb:   "Use your Mistral Vibe plan through the vibe program. No API key needed.",
			Program: "vibe",
		},
		{
			Kind: ClaudeKey, Name: "Anthropic API key",
			Blurb:   "Pay per use with a key from console.anthropic.com.",
			UsesKey: true, AsksModel: true, DefaultAddress: "https://api.anthropic.com/v1", DefaultModel: "claude-sonnet-4-6",
		},
		{
			Kind: Gateway, Name: "Any OpenAI-compatible gateway",
			Blurb:   "OpenRouter, DeepSeek, Mistral, Subq, a local Ollama, or any server that speaks the OpenAI protocol.",
			UsesKey: true, AsksAddress: true, AsksModel: true,
		},
		{
			Kind: Bedrock, Name: "Amazon Bedrock",
			Blurb:   "Use AWS Bedrock models with your AWS access key, or a single Bedrock API key.",
			UsesKey: true, UsesSecret: true, AsksRegion: true, AsksModel: true, DefaultModel: "amazon.nova-lite-v1:0",
		},
	}
}

func lookup(kind Kind) (Provider, bool) {
	for _, p := range catalog() {
		if p.Kind == kind {
			return p, true
		}
	}
	return Provider{}, false
}
