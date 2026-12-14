package provider

import "github.com/maiphucgiang/gpt2api/internal/model"

func parseModelLanes(value map[string]any) model.Lanes {
	lanes := model.Lanes{}
	miniSlugs := map[string]bool{}
	categories, _ := value["categories"].([]any)
	for _, raw := range categories {
		category, _ := raw.(map[string]any)
		if aiString(category, "model_lane") != "thinking_mini" {
			continue
		}
		if slug := aiString(category, "default_model"); slug != "" {
			miniSlugs[slug] = true
		}
	}
	versions, _ := value["versions"].([]any)
	for _, raw := range versions {
		if len(lanes) == 4 {
			break
		}
		version, _ := raw.(map[string]any)
		if enabled, ok := version["enabled"].(bool); ok && !enabled {
			continue
		}
		presets, _ := version["intelligence_presets"].([]any)
		for _, rawPreset := range presets {
			preset, _ := rawPreset.(map[string]any)
			if aiString(preset, "preset_type") != "available" {
				continue
			}
			lane := ""
			switch aiString(preset, "lane") {
			case "instant":
				lane = "auto"
			case "thinking":
				lane = "thinking"
			case "pro":
				lane = "pro"
			}
			slug := aiString(preset, "model_slug")
			if lane != "" && slug != "" {
				if _, exists := lanes[lane]; !exists {
					lanes[lane] = slug
				}
			}
		}
		if _, exists := lanes["thinking-mini"]; !exists {
			slugs, _ := version["slugs"].([]any)
			for _, rawSlug := range slugs {
				slug := stringValue(rawSlug)
				if miniSlugs[slug] {
					lanes["thinking-mini"] = slug
					break
				}
			}
		}
	}
	return lanes
}
