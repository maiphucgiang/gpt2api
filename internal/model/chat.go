package model

import "strings"

type ChatRoute struct {
	Mode           string
	PoolCandidates []string
	Console        bool
	OpenAI         bool
	Image          bool
}

func ResolveChat(id string) (ChatRoute, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ChatRoute{}, false
	}
	// Keep the legacy chat-completions compatibility path for image clients,
	// while the model remains hidden from the normal chat catalog.
	if IsOpenAIImage(id) {
		return ChatRoute{OpenAI: true, Image: true, PoolCandidates: []string{"basic", "super", "heavy"}}, true
	}
	if isOpenAIChatModel(id) {
		return ChatRoute{OpenAI: true, PoolCandidates: []string{"basic", "super", "heavy"}}, true
	}
	return ChatRoute{}, false
}

func isOpenAIChatModel(id string) bool {
	switch strings.TrimSpace(id) {
	case "auto",
		"thinking",
		"thinking-mini",
		"pro":
		return true
	default:
		return false
	}
}
