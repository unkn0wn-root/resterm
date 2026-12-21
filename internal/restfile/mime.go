package restfile

import "strings"

// IsMultipartMime reports whether ct names a multipart media type. ct may be a
// raw header value with parameters, e.g. "multipart/form-data; boundary=x".
func IsMultipartMime(ct string) bool {
	ct = strings.TrimSpace(ct)
	const prefix = "multipart/"
	return len(ct) >= len(prefix) && strings.EqualFold(ct[:len(prefix)], prefix)
}

// IsNDJSONMime reports whether ct names a newline-delimited JSON media type.
// ct may be a raw header value with parameters, e.g. "application/x-ndjson; charset=utf-8".
func IsNDJSONMime(ct string) bool {
	mediaType, _, _ := strings.Cut(ct, ";")
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "application/x-ndjson", "application/ndjson", "application/jsonl", "application/json-lines",
		"application/x-jsonlines", "application/jsonlines":
		return true
	default:
		return false
	}
}
