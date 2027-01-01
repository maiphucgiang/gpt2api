package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maiphucgiang/gpt2api/internal/accounts"
	"github.com/maiphucgiang/gpt2api/internal/protocol"
)

func TestOpenAIImageTextOnlyCompletionTerminatesAfterFourStablePolls(t *testing.T) {
	tests := []struct {
		name                 string
		status               string
		includeFinishDetails bool
	}{
		{name: "message status", status: "finished_successfully", includeFinishDetails: false},
		{name: "finish details", status: "", includeFinishDetails: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var polls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/backend-api/conversation/conversation-text-only" {
					t.Fatalf("unexpected path %s", r.URL.Path)
				}
				polls.Add(1)
				_ = json.NewEncoder(w).Encode(openAIImageTextOnlyConversation(test.status, true, test.includeFinishDetails))
			}))
			defer server.Close()

			client := NewOpenAIImage(server.URL, server.Client(), nil, 10*time.Second)
			client.pollInterval = time.Millisecond
			started := time.Now()
			_, err := client.pollConversation(context.Background(), accounts.Account{}, "conversation-text-only")
			if err == nil || time.Since(started) >= 2*time.Second {
				t.Fatalf("text-only completion did not terminate quickly: elapsed=%s err=%v", time.Since(started), err)
			}
			var upstream *protocol.UpstreamError
			if !errors.As(err, &upstream) || upstream.Status != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "text_only_completion") {
				t.Fatalf("unexpected text-only error: %v", err)
			}
			if polls.Load() != 4 {
				t.Fatalf("text-only completion used %d polls, want 4", polls.Load())
			}
		})
	}
}

func TestOpenAIImageTextOnlyCompletionResetsStreakOnProgress(t *testing.T) {
	const fileID = "file_000000001234567890abcdef12345678"
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch polls.Add(1) {
		case 1, 2, 3, 5, 6:
			_ = json.NewEncoder(w).Encode(openAIImageTextOnlyConversation("finished_successfully", true, false))
		case 4:
			_ = json.NewEncoder(w).Encode(openAIImageTextOnlyConversation("in_progress", true, false))
		default:
			writeGeneratedImageConversation(w, fileID)
		}
	}))
	defer server.Close()

	client := NewOpenAIImage(server.URL, server.Client(), nil, 10*time.Second)
	client.pollInterval = time.Millisecond
	refs, err := client.pollConversation(context.Background(), accounts.Account{}, "conversation-reset")
	if err != nil || len(refs) != 1 || refs[0] != fileID || polls.Load() != 7 {
		t.Fatalf("expected the image on poll 7, got refs=%v polls=%d err=%v", refs, polls.Load(), err)
	}
}

func TestOpenAIImageTextOnlyCompletionRequiresConservativeSignals(t *testing.T) {
	tests := []struct {
		name             string
		status           string
		endTurn          bool
		toolMessage      bool
		contentType      string
		assistantAsync   bool
		assistantChannel string
		includeAssistant bool
	}{
		{name: "in progress", status: "in_progress", endTurn: true, contentType: "text", includeAssistant: true},
		{name: "continues turn", status: "finished_successfully", endTurn: false, contentType: "text", includeAssistant: true},
		{name: "non text assistant", status: "finished_successfully", endTurn: true, contentType: "multimodal_text", includeAssistant: true},
		{name: "plain text tool", status: "finished_successfully", endTurn: true, toolMessage: true, contentType: "text", includeAssistant: true},
		{name: "assistant async task", status: "finished_successfully", endTurn: true, contentType: "text", assistantAsync: true, includeAssistant: true},
		{name: "assistant commentary channel", status: "finished_successfully", endTurn: true, contentType: "text", assistantChannel: "commentary", includeAssistant: true},
		{name: "no assistant after user", status: "finished_successfully", endTurn: true, contentType: "text"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assistant := openAIImageTextAssistant(test.status, test.endTurn, test.status == "in_progress", test.contentType)
			if test.assistantAsync {
				assistant["metadata"] = map[string]any{"async_task_type": "image_gen"}
			}
			if test.assistantChannel != "" {
				assistant["channel"] = test.assistantChannel
			}
			value := openAIImageTextOnlyConversationWithTool(assistant, test.toolMessage)
			if !test.includeAssistant {
				delete(value["mapping"].(map[string]any), "assistant")
			}
			if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
				t.Fatalf("unsafe conversation was classified as %q", reason)
			}
		})
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsMissingUser(t *testing.T) {
	tests := []struct {
		name    string
		message map[string]any
	}{
		{
			name: "system",
			message: map[string]any{
				"author":  map[string]any{"role": "system"},
				"content": map[string]any{"content_type": "text", "parts": []any{"system text"}},
			},
		},
		{
			name:    "finished assistant",
			message: openAIImageTextAssistant("finished_successfully", true, false, "text"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := map[string]any{
				"current_node": "only",
				"mapping":      map[string]any{"only": openAIImageTestNode("", test.message)},
			}
			if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
				t.Fatalf("branch without a user message was classified as %q", reason)
			}
		})
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsTrailingSystemContent(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, false)
	mapping := value["mapping"].(map[string]any)
	mapping["trailing-system"] = openAIImageTestNode("assistant", map[string]any{
		"author":  map[string]any{"role": "system"},
		"content": map[string]any{"content_type": "text", "parts": []any{"system text"}},
	})
	value["current_node"] = "trailing-system"
	if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
		t.Fatalf("trailing system content was classified as %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsToolMessages(t *testing.T) {
	tests := []struct {
		name      string
		toolAfter bool
	}{
		{name: "before assistant"},
		{name: "after assistant", toolAfter: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := openAIImageTextOnlyConversation("finished_successfully", true, false)
			mapping := value["mapping"].(map[string]any)
			tool := openAIImageTestNode("user", map[string]any{
				"author":  map[string]any{"role": "tool"},
				"content": map[string]any{"content_type": "text", "parts": []any{"tool text placeholder"}},
			})
			if test.toolAfter {
				tool["parent"] = "assistant"
				mapping["trailing-tool"] = tool
				value["current_node"] = "trailing-tool"
			} else {
				mapping["assistant"].(map[string]any)["parent"] = "tool"
				mapping["tool"] = tool
				value["current_node"] = "assistant"
			}
			if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
				t.Fatalf("tool message must prevent text-only completion, got %q", reason)
			}
		})
	}
}

func TestOpenAIImageTextOnlyCompletionDoesNotKillDelayedImage(t *testing.T) {
	const fileID = "file_000000001234567890abcdef12345678"
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/conversation/conversation-delayed-image" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		poll := polls.Add(1)
		if poll <= 10 {
			_ = json.NewEncoder(w).Encode(openAIImageTextOnlyConversationWithTool(
				openAIImageTextAssistant("finished_successfully", true, false, "text"), true,
			))
			return
		}
		writeGeneratedImageConversation(w, fileID)
	}))
	defer server.Close()

	client := NewOpenAIImage(server.URL, server.Client(), nil, 10*time.Second)
	client.pollInterval = time.Millisecond
	refs, err := client.pollConversation(context.Background(), accounts.Account{}, "conversation-delayed-image")
	if err != nil || len(refs) != 1 || refs[0] != fileID {
		t.Fatalf("delayed image was not returned: refs=%v err=%v", refs, err)
	}
	if polls.Load() != 11 {
		t.Fatalf("delayed image used %d polls, want 11", polls.Load())
	}
}

func TestOpenAIImageTextOnlyCompletionKeepsImagesBeforeTextTerminal(t *testing.T) {
	const fileID = "file_000000001234567890abcdef12345678"
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls.Add(1)
		_ = json.NewEncoder(w).Encode(openAIImageTextAndGeneratedConversation(fileID))
	}))
	defer server.Close()

	client := NewOpenAIImage(server.URL, server.Client(), nil, 10*time.Second)
	client.pollInterval = time.Millisecond
	refs, err := client.pollConversation(context.Background(), accounts.Account{}, "conversation-image-priority")
	if err != nil || len(refs) != 1 || refs[0] != fileID {
		t.Fatalf("image result lost to text terminal detection: refs=%v err=%v", refs, err)
	}
	if polls.Load() != 1 {
		t.Fatalf("image result required %d polls, want 1", polls.Load())
	}
}

func TestOpenAIImageTextOnlyCompletionUsesCurrentBranch(t *testing.T) {
	value := map[string]any{
		"current_node": "active-assistant",
		"mapping": map[string]any{
			"user": openAIImageTestNode("", map[string]any{
				"author":  map[string]any{"role": "user"},
				"content": map[string]any{"content_type": "text", "parts": []any{"画图"}},
			}),
			"old-tool": openAIImageTestNode("user", map[string]any{
				"author":   map[string]any{"role": "tool"},
				"metadata": map[string]any{"async_task_type": "image_gen"},
				"content":  map[string]any{"content_type": "multimodal_text", "parts": []any{"等待图片"}},
			}),
			"old-assistant":    openAIImageTestNode("old-tool", openAIImageTextAssistant("in_progress", false, false, "multimodal_text")),
			"active-assistant": openAIImageTestNode("user", openAIImageTextAssistant("finished_successfully", true, false, "text")),
		},
	}
	if reason := openAIImageTextOnlyCompletionReason(value); reason != openAIImageTextOnlyCompletionReasonValue {
		t.Fatalf("unrelated branch changed active result: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionIgnoresUserInputAsset(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, false)
	mapping := value["mapping"].(map[string]any)
	userNode := mapping["user"].(map[string]any)
	userMessage := userNode["message"].(map[string]any)
	userMessage["content"] = map[string]any{
		"content_type": "multimodal_text",
		"parts": []any{map[string]any{
			"content_type":  "image_asset_pointer",
			"asset_pointer": "file-service://user-upload",
		}},
	}
	if reason := openAIImageTextOnlyCompletionReason(value); reason != openAIImageTextOnlyCompletionReasonValue {
		t.Fatalf("user input asset changed text-only result: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionAcceptsFinalAssistantChannel(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, false)
	assistant := value["mapping"].(map[string]any)["assistant"].(map[string]any)["message"].(map[string]any)
	assistant["channel"] = "final"
	if reason := openAIImageTextOnlyCompletionReason(value); reason != openAIImageTextOnlyCompletionReasonValue {
		t.Fatalf("final assistant channel changed text-only result: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionAllowsTrailingEmptyMessage(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, false)
	mapping := value["mapping"].(map[string]any)
	mapping["placeholder"] = openAIImageTestNode("assistant", nil)
	value["current_node"] = "placeholder"
	if reason := openAIImageTextOnlyCompletionReason(value); reason != openAIImageTextOnlyCompletionReasonValue {
		t.Fatalf("trailing empty message changed text-only result: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsExplicitNullCurrentNode(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, false)
	value["current_node"] = nil
	if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
		t.Fatalf("explicit null current_node must not fall back to leaf: %q", reason)
	}
	delete(value, "current_node")
	if reason := openAIImageTextOnlyCompletionReason(value); reason != openAIImageTextOnlyCompletionReasonValue {
		t.Fatalf("absent current_node with unique leaf should still work: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsUnresolvedCurrentNode(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, false)
	value["current_node"] = "nonexistent-node"
	if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
		t.Fatalf("unresolved non-empty current_node must not fall back to leaf: %q", reason)
	}
	value["current_node"] = 123
	if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
		t.Fatalf("non-string current_node must not fall back to leaf: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsNonObjectMessage(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, false)
	mapping := value["mapping"].(map[string]any)
	mapping["weird-tail"] = map[string]any{"parent": "assistant", "message": "pending"}
	value["current_node"] = "weird-tail"
	if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
		t.Fatalf("non-map trailing message must fail branch inspection: %q", reason)
	}

	// Non-map message on the parent chain itself must also fail.
	value2 := openAIImageTextOnlyConversation("finished_successfully", true, false)
	mapping2 := value2["mapping"].(map[string]any)
	mapping2["broken-mid"] = map[string]any{"parent": "user", "message": []any{"partial"}}
	assistantNode := mapping2["assistant"].(map[string]any)
	assistantNode["parent"] = "broken-mid"
	if reason := openAIImageTextOnlyCompletionReason(value2); reason != "" {
		t.Fatalf("non-map message on branch chain must fail: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsConflictingProgressAndChannelType(t *testing.T) {
	value := openAIImageTextOnlyConversation("finished_successfully", true, true)
	mapping := value["mapping"].(map[string]any)
	assistantNode := mapping["assistant"].(map[string]any)
	msg := assistantNode["message"].(map[string]any)
	meta := msg["metadata"].(map[string]any)
	meta["finish_details"] = map[string]any{"type": "in_progress"}
	if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
		t.Fatalf("finish_details.type=in_progress must veto completion: %q", reason)
	}

	value2 := openAIImageTextOnlyConversation("finished_successfully", true, false)
	msg2 := value2["mapping"].(map[string]any)["assistant"].(map[string]any)["message"].(map[string]any)
	msg2["channel"] = 123
	if reason := openAIImageTextOnlyCompletionReason(value2); reason != "" {
		t.Fatalf("non-string channel must veto completion: %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionRejectsAmbiguousBranches(t *testing.T) {
	value := map[string]any{
		"mapping": map[string]any{
			"user": openAIImageTestNode("", map[string]any{
				"author": map[string]any{"role": "user"},
			}),
			"assistant-a": openAIImageTestNode("user", map[string]any{
				"author": map[string]any{"role": "assistant"}, "status": "finished_successfully", "end_turn": true,
				"create_time": 2, "content": map[string]any{"content_type": "text", "parts": []any{"a"}},
			}),
			"assistant-b": openAIImageTestNode("user", map[string]any{
				"author": map[string]any{"role": "assistant"}, "status": "finished_successfully", "end_turn": true,
				"create_time": 99, "content": map[string]any{"content_type": "text", "parts": []any{"b"}},
			}),
		},
	}
	if reason := openAIImageTextOnlyCompletionReason(value); reason != "" {
		t.Fatalf("ambiguous branch was classified as %q", reason)
	}
}

func TestOpenAIImageTextOnlyCompletionPreservesSubmissionUncertainty(t *testing.T) {
	terminal := &protocol.UpstreamError{
		Status:  http.StatusUnprocessableEntity,
		Message: "OpenAI image generation stopped by upstream: text_only_completion",
	}
	err := &ImageExecutionError{Stage: "poll", Err: terminal}
	if !ImageSubmissionUncertain(err) {
		t.Fatal("poll failure must not trigger automatic regeneration")
	}
	var upstream *protocol.UpstreamError
	if !errors.As(err, &upstream) || upstream.Status != http.StatusUnprocessableEntity {
		t.Fatalf("poll failure lost its 422 status: %v", err)
	}
}

func openAIImageTextOnlyConversation(status string, endTurn, includeFinishDetails bool) map[string]any {
	return openAIImageTextOnlyConversationWithTool(openAIImageTextAssistant(status, endTurn, includeFinishDetails, "text"), false)
}

func openAIImageTextOnlyConversationWithTool(assistant map[string]any, includeTool bool) map[string]any {
	assistantParent := "user"
	mapping := map[string]any{
		"user": openAIImageTestNode("", map[string]any{
			"author":  map[string]any{"role": "user"},
			"content": map[string]any{"content_type": "text", "parts": []any{"请生成一张图"}},
		}),
	}
	if includeTool {
		mapping["tool"] = openAIImageTestNode("user", map[string]any{
			"author":  map[string]any{"role": "tool"},
			"content": map[string]any{"content_type": "text", "parts": []any{"正在生成"}},
		})
		assistantParent = "tool"
	}
	mapping["assistant"] = openAIImageTestNode(assistantParent, assistant)
	return map[string]any{"current_node": "assistant", "mapping": mapping}
}

func openAIImageTextAssistant(status string, endTurn, includeFinishDetails bool, contentType string) map[string]any {
	message := map[string]any{
		"author":      map[string]any{"role": "assistant"},
		"content":     map[string]any{"content_type": contentType, "parts": []any{"这是帮助说明文本"}},
		"end_turn":    endTurn,
		"status":      status,
		"create_time": 2,
	}
	if includeFinishDetails {
		message["metadata"] = map[string]any{"finish_details": map[string]any{"type": "finished_successfully"}}
	}
	return message
}

func openAIImageTestNode(parent string, message map[string]any) map[string]any {
	node := map[string]any{"message": message}
	if parent != "" {
		node["parent"] = parent
	}
	return node
}

func openAIImageTextAndGeneratedConversation(fileID string) map[string]any {
	return map[string]any{
		"current_node": "assistant",
		"mapping": map[string]any{
			"user": openAIImageTestNode("", map[string]any{
				"author":  map[string]any{"role": "user"},
				"content": map[string]any{"content_type": "text", "parts": []any{"请生成一张图"}},
			}),
			"tool": openAIImageTestNode("user", map[string]any{
				"author":   map[string]any{"role": "tool"},
				"metadata": map[string]any{"async_task_type": "image_gen"},
				"content": map[string]any{"parts": []any{
					map[string]any{"content_type": "image_asset_pointer", "asset_pointer": "file-service://" + fileID},
				}},
			}),
			"assistant": openAIImageTestNode("tool", openAIImageTextAssistant("finished_successfully", true, false, "text")),
		},
	}
}
