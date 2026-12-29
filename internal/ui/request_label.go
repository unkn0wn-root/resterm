package ui

import (
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func requestNavLabel(req *restfile.Request, resolver *vars.Resolver, fallback string) string {
	if req == nil {
		return strings.TrimSpace(fallback)
	}
	name := expandStatusText(resolver, req.Metadata.Name)
	if name == "" {
		name = expandStatusText(resolver, req.URL)
	}
	label := strings.TrimSpace(name)
	if label == "" {
		label = strings.TrimSpace(fallback)
	}
	return condense(label, 120)
}

func compactStrings(values ...string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func requestTarget(req *restfile.Request) string {
	if req == nil {
		return ""
	}
	if target := strings.TrimSpace(req.URL); target != "" {
		return target
	}
	grpc := req.GRPC
	if grpc == nil {
		return ""
	}
	if target := strings.TrimSpace(grpc.FullMethod); target != "" {
		return target
	}
	service := strings.TrimSpace(grpc.Service)
	method := strings.TrimSpace(grpc.Method)
	switch {
	case service != "" && method != "":
		return fmt.Sprintf("%s.%s", service, method)
	case method != "":
		return method
	case service != "":
		return service
	}
	if target := strings.TrimSpace(grpc.Target); target != "" {
		return target
	}
	if target := strings.TrimSpace(grpc.Package); target != "" {
		return target
	}
	return ""
}

func joinTags(tags []string, max int) string {
	if len(tags) == 0 {
		return ""
	}
	clean := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	shown := clean
	rem := 0
	if max > 0 && len(clean) > max {
		shown = clean[:max]
		rem = len(clean) - max
	}
	for idx, t := range shown {
		shown[idx] = "#" + t
	}
	if rem > 0 {
		shown = append(shown, fmt.Sprintf("+%d", rem))
	}
	return strings.Join(shown, " ")
}

func condense(s string, limit int) string {
	if s == "" {
		return ""
	}
	flat := strings.Join(strings.Fields(s), " ")
	if limit > 0 {
		r := []rune(flat)
		if len(r) > limit {
			cut := limit
			if cut > 3 {
				cut = limit - 3
			}
			return string(r[:cut]) + "..."
		}
	}
	return flat
}
