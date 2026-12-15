package model

import "time"

type Capability uint8

const (
	Chat Capability = 1 << iota
	Image
	ImageEdit
	Video
	ConsoleChat
)

type Spec struct {
	ID         string
	Name       string
	OwnedBy    string
	Created    int64
	Capability Capability
	Enabled    bool
}

func (s Spec) Public() map[string]any {
	return map[string]any{
		"id":       s.ID,
		"object":   "model",
		"created":  s.Created,
		"owned_by": s.OwnedBy,
		"name":     s.Name,
	}
}

func Catalog() []Spec {
	created := time.Now().Unix()
	items := []Spec{
		{"auto", "Auto", "openai", created, Chat, true},
		{"thinking", "Thinking", "openai", created, Chat, true},
		{"thinking-mini", "Thinking Mini", "openai", created, Chat, true},
		{"pro", "Pro", "openai", created, Chat, true},
		{"gpt-image-2", "GPT Image 2", "openai-compatible", created, Image, true},
		{"gpt-image-2.5", "GPT Image 2.5", "openai-compatible", created, Image | ImageEdit, true},
		{"gpt-image-2.6", "GPT Image 2.6", "openai-compatible", created, Image | ImageEdit, true},
	}
	return items
}

func Find(items []Spec, id string) (Spec, bool) {
	for _, item := range items {
		if item.Enabled && item.ID == id {
			return item, true
		}
	}
	return Spec{}, false
}
