package provider

import (
	"encoding/json"
	"sort"
	"strings"
)

const (
	openAIImageTextOnlyCompletionReasonValue = "text_only_completion"
	openAIImageTextOnlyStreakLimit           = 4
)

type openAIImageActiveMessage struct {
	id      string
	message map[string]any
}

func openAIImageTextOnlyCompletionReason(value any) string {
	reason, _ := openAIImageTextOnlyCompletion(value)
	return reason
}

func openAIImageTextOnlyCompletion(value any) (string, string) {
	root, ok := value.(map[string]any)
	if !ok {
		return "", ""
	}
	mapping, ok := root["mapping"].(map[string]any)
	if !ok || len(mapping) == 0 {
		return "", ""
	}
	path, ok := openAIImageActiveBranch(root, mapping)
	if !ok {
		return "", ""
	}

	lastUser := -1
	for index, record := range path {
		if openAIImageMessageRole(record.message) == "user" {
			lastUser = index
		}
	}

	lastAssistant := -1
	for index := lastUser + 1; index < len(path); index++ {
		record := path[index]
		message := record.message
		role := openAIImageMessageRole(message)
		if role == "tool" {
			metadata := openAIImageMessageMetadata(message)
			if strings.TrimSpace(stringValue(metadata["async_task_type"])) != "" ||
				hasOpenAIImageAssetPointer(message) || openAIImageMessageContentType(message) != "text" {
				return "", ""
			}
		}
		if hasOpenAIImageAssetPointer(message) {
			return "", ""
		}
		if role == "assistant" {
			metadata := openAIImageMessageMetadata(message)
			if strings.TrimSpace(stringValue(metadata["async_task_type"])) != "" {
				return "", ""
			}
			lastAssistant = index
		}
	}
	if lastAssistant < 0 {
		return "", ""
	}
	for index := lastAssistant + 1; index < len(path); index++ {
		if role := openAIImageMessageRole(path[index].message); role != "" && role != "system" {
			return "", ""
		}
	}

	target := path[lastAssistant]
	message := target.message
	if openAIImageMessageContentType(message) != "text" {
		return "", ""
	}
	metadata := openAIImageMessageMetadata(message)
	status := strings.ToLower(strings.TrimSpace(stringValue(message["status"])))
	metadataStatus := strings.ToLower(strings.TrimSpace(stringValue(metadata["status"])))
	if status == "in_progress" || metadataStatus == "in_progress" {
		return "", ""
	}
	finishDetails, _ := metadata["finish_details"].(map[string]any)
	finishType := strings.ToLower(strings.TrimSpace(stringValue(finishDetails["type"])))
	if status != "finished_successfully" && finishType != "finished_successfully" {
		return "", ""
	}
	if endTurn, ok := message["end_turn"].(bool); ok && !endTurn {
		return "", ""
	}

	return openAIImageTextOnlyCompletionReasonValue, openAIImageTextOnlyFingerprint(target)
}

func openAIImageActiveBranch(root, mapping map[string]any) ([]openAIImageActiveMessage, bool) {
	currentNode, _ := root["current_node"].(string)
	currentNode = strings.TrimSpace(currentNode)
	if currentNode != "" {
		if _, ok := mapping[currentNode]; ok {
			return openAIImageBuildBranch(mapping, currentNode)
		}
	}

	parents := map[string]bool{}
	for _, rawNode := range mapping {
		node, ok := rawNode.(map[string]any)
		if !ok {
			continue
		}
		parent, ok := openAIImageParentID(node)
		if ok && parent != "" {
			parents[parent] = true
		}
	}
	leaves := make([]string, 0, len(mapping))
	for messageID := range mapping {
		if !parents[messageID] {
			leaves = append(leaves, messageID)
		}
	}
	if len(leaves) == 0 {
		return nil, false
	}
	sort.Strings(leaves)
	if len(leaves) == 1 {
		return openAIImageBuildBranch(mapping, leaves[0])
	}
	// Without current_node, only a uniquely newest leaf is safe to inspect.
	latest := ""
	var latestTime float64
	for _, messageID := range leaves {
		createdAt, ok := openAIImageCreateTime(mapping[messageID])
		if !ok {
			return nil, false
		}
		if latest == "" {
			latest = messageID
			latestTime = createdAt
			continue
		}
		if createdAt == latestTime {
			return nil, false
		}
		if createdAt > latestTime {
			latest = messageID
			latestTime = createdAt
		}
	}
	return openAIImageBuildBranch(mapping, latest)
}

func openAIImageBuildBranch(mapping map[string]any, currentNode string) ([]openAIImageActiveMessage, bool) {
	reverse := make([]openAIImageActiveMessage, 0, len(mapping))
	seen := make(map[string]bool, len(mapping))
	for len(reverse) < len(mapping) {
		if currentNode == "" || seen[currentNode] {
			return nil, false
		}
		seen[currentNode] = true
		rawNode, ok := mapping[currentNode]
		if !ok {
			return nil, false
		}
		node, ok := rawNode.(map[string]any)
		if !ok {
			return nil, false
		}
		message, _ := node["message"].(map[string]any)
		reverse = append(reverse, openAIImageActiveMessage{id: currentNode, message: message})
		parent, ok := openAIImageParentID(node)
		if !ok {
			return nil, false
		}
		if parent == "" {
			path := make([]openAIImageActiveMessage, len(reverse))
			for index := range reverse {
				path[len(reverse)-index-1] = reverse[index]
			}
			return path, true
		}
		if _, ok := mapping[parent]; !ok {
			return nil, false
		}
		currentNode = parent
	}
	return nil, false
}

func openAIImageParentID(node map[string]any) (string, bool) {
	parent, ok := node["parent"]
	if !ok || parent == nil {
		return "", true
	}
	value, ok := parent.(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(value), true
}

func openAIImageCreateTime(rawNode any) (float64, bool) {
	node, ok := rawNode.(map[string]any)
	if !ok {
		return 0, false
	}
	message, _ := node["message"].(map[string]any)
	return numberValue(message["create_time"])
}

func openAIImageMessageRole(message map[string]any) string {
	author, _ := message["author"].(map[string]any)
	role := stringValue(author["role"])
	if role == "" {
		role = stringValue(message["role"])
	}
	return strings.ToLower(strings.TrimSpace(role))
}

func openAIImageMessageMetadata(message map[string]any) map[string]any {
	metadata, _ := message["metadata"].(map[string]any)
	return metadata
}

func openAIImageMessageContentType(message map[string]any) string {
	content, _ := message["content"].(map[string]any)
	return strings.ToLower(strings.TrimSpace(stringValue(content["content_type"])))
}

func openAIImageTextOnlyFingerprint(record openAIImageActiveMessage) string {
	content, err := json.Marshal(record.message["content"])
	if err != nil {
		return record.id + "\x00" + stringValue(record.message["content"])
	}
	return record.id + "\x00" + string(content)
}
