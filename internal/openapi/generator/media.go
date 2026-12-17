package generator

import (
	"mime"
	"strings"

	"golang.org/x/net/http/httpguts"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type mediaKind uint8

const (
	mediaOther mediaKind = iota
	mediaJSON
	mediaVendorJSON
	mediaFormURLEncoded
	mediaMultipart
	mediaXML
	mediaTextXML
	mediaPlainText
	mediaText
	mediaKinds
)

// Lower ranks win when a request body has several media types.
var requestMediaRank = [mediaKinds]int{
	mediaJSON:           0,
	mediaVendorJSON:     1,
	mediaFormURLEncoded: 2,
	mediaMultipart:      3,
	mediaXML:            4,
	mediaTextXML:        4,
	mediaPlainText:      5,
	mediaText:           6,
	mediaOther:          6,
}

// Higher bonuses win when Accept is picked from the responses.
var responseMediaBonus = [mediaKinds]int{
	mediaJSON:       12,
	mediaVendorJSON: 10,
	mediaXML:        6,
	mediaTextXML:    6,
	mediaPlainText:  3,
}

// Lower ranks win when a mock is picked as the default.
var mockMediaRank = [mediaKinds]int{
	mediaJSON:           0,
	mediaVendorJSON:     1,
	mediaTextXML:        2,
	mediaPlainText:      2,
	mediaText:           2,
	mediaXML:            3,
	mediaFormURLEncoded: 3,
	mediaMultipart:      3,
	mediaOther:          3,
}

const mockMediaRankNone = 4

func classifyMedia(contentType string) mediaKind {
	mt := baseMediaType(contentType)
	text := strings.HasPrefix(mt, "text/")
	switch {
	case mt == model.MediaTypeJSON:
		return mediaJSON
	case strings.HasSuffix(mt, mediaTypeJSONSuffix):
		return mediaVendorJSON
	case mt == model.MediaTypeFormURLEncoded:
		return mediaFormURLEncoded
	case mt == model.MediaTypeMultipartForm:
		return mediaMultipart
	case mt == mediaTypeXML || mt == mediaTypeTextXML ||
		strings.HasSuffix(mt, mediaTypeXMLSuffix):
		if text {
			return mediaTextXML
		}
		return mediaXML
	case mt == mediaTypePlainText:
		return mediaPlainText
	case text:
		return mediaText
	default:
		return mediaOther
	}
}

func baseMediaType(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err == nil {
		return strings.ToLower(mediaType)
	}
	mediaType, _, _ = strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(mediaType))
}

// A content type goes into a header, which the file expands when it sends a
// request, so one with {{ is refused like an invalid one.
func safeContentType(contentType string) (string, bool) {
	contentType = strings.TrimSpace(contentType)
	if contentType != "" && (!httpguts.ValidHeaderFieldValue(contentType) || vars.HasPlaceholder(contentType)) {
		return "", false
	}
	return contentType, true
}
