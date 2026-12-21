package restfile

import "strings"

// IsMultipartMime reports whether ct names a multipart media type. ct may be a
// raw header value with parameters, e.g. "multipart/form-data; boundary=x".
func IsMultipartMime(ct string) bool {
	ct = strings.TrimSpace(ct)
	const prefix = "multipart/"
	return len(ct) >= len(prefix) && strings.EqualFold(ct[:len(prefix)], prefix)
}

// IsNDJSONMime reports whether ct names an NDJSON media type whose
// specification requires a terminating LF ("application/x-ndjson" or
// "application/ndjson"). ct may include parameters such as "; charset=utf-8".
func IsNDJSONMime(ct string) bool {
	switch mimeMediaType(ct) {
	case "application/x-ndjson", "application/ndjson":
		return true
	default:
		return false
	}
}

// IsJSONLinesMime reports whether ct names a JSON Lines media type whose
// specification recommends, rather than requires, a terminating LF.
func IsJSONLinesMime(ct string) bool {
	switch mimeMediaType(ct) {
	case "application/jsonl", "application/json-lines", "application/x-jsonlines", "application/jsonlines":
		return true
	default:
		return false
	}
}

func mimeMediaType(ct string) string {
	mediaType, _, _ := strings.Cut(ct, ";")
	return strings.ToLower(strings.TrimSpace(mediaType))
}
