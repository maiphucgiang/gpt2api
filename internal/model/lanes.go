package model

import "strings"

// Lanes maps public chat lane names to account-specific upstream model slugs.
type Lanes map[string]string

func ResolveUpstreamModel(lanes Lanes, id string) (string, bool) {
	upstream, ok := lanes[strings.TrimSpace(id)]
	if !ok || upstream == "" {
		return "", false
	}
	return upstream, true
}

// LanesFromFields reads the persisted or directly constructed lane table.
func LanesFromFields(fields map[string]any) Lanes {
	switch typed := fields["model_lanes"].(type) {
	case map[string]string:
		return Lanes(typed)
	case map[string]any:
		lanes := make(Lanes, len(typed))
		for id, raw := range typed {
			if upstream, ok := raw.(string); ok {
				lanes[id] = upstream
			}
		}
		return lanes
	default:
		return nil
	}
}

func UpstreamModelForAccount(fields map[string]any, id string) (string, bool) {
	lanes := LanesFromFields(fields)
	if len(lanes) == 0 {
		if strings.TrimSpace(id) == "auto" {
			return "auto", true
		}
		return "", false
	}
	return ResolveUpstreamModel(lanes, id)
}
