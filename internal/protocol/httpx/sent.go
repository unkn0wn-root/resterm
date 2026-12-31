package httpx

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	httptarget "github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/http/version"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/tlsconfig"
)

// MaxSentBodyBytes limits the request body saved for replay.
// Larger bodies are omitted in full to prevent partial uploads.
const MaxSentBodyBytes = 256 << 10

// SentGraphQL holds the operation sent in a subscribe frame instead of an HTTP body.
type SentGraphQL struct {
	Query         string
	OperationName string
	Variables     string
}

// SentRequest captures the request before auth and the default User-Agent are applied.
type SentRequest struct {
	Method        string
	URL           string
	Headers       http.Header
	Body          []byte
	BodyOmitted   bool
	GraphQL       *SentGraphQL
	Settings      map[string]string
	NonReplayable bool
}

// Wrapping the reader would prevent net/http from inferring ContentLength
// and GetBody. Copy known reader types and omit anything else.
func captureSentBody(rd io.Reader) ([]byte, bool) {
	switch v := rd.(type) {
	case nil:
		return nil, false
	case *bytes.Reader:
		if v.Len() > MaxSentBodyBytes {
			return nil, true
		}
		snap := *v
		buf := make([]byte, snap.Len())
		_, _ = io.ReadFull(&snap, buf)
		return buf, false
	case *strings.Reader:
		if v.Len() > MaxSentBodyBytes {
			return nil, true
		}
		snap := *v
		buf := make([]byte, snap.Len())
		_, _ = io.ReadFull(&snap, buf)
		return buf, false
	case *bytes.Buffer:
		b := v.Bytes()
		if len(b) > MaxSentBodyBytes {
			return nil, true
		}
		return slices.Clone(b), false
	default:
		return nil, true
	}
}

func buildSentRequest(
	req *restfile.Request,
	httpReq *http.Request,
	explicitHost string,
	body []byte,
	bodyOmitted bool,
	opts Options,
) *SentRequest {
	hdr := httpReq.Header.Clone()
	if hdr == nil {
		hdr = make(http.Header)
	}
	if explicitHost != "" {
		hdr.Set("Host", explicitHost)
	}
	set, nonReplayable := sentSettings(opts, req.WebSocket != nil)
	if bodyOmitted || wsStepsNonReplayable(req.WebSocket) {
		nonReplayable = true
	}
	return &SentRequest{
		Method:        httpReq.Method,
		URL:           httpReq.URL.String(),
		Headers:       hdr,
		Body:          body,
		BodyOmitted:   bodyOmitted,
		Settings:      set,
		NonReplayable: nonReplayable,
	}
}

func sentSettings(opts Options, isWS bool) (map[string]string, bool) {
	var (
		out           map[string]string
		nonReplayable bool
	)
	put := func(k, v string) {
		if out == nil {
			out = make(map[string]string)
		}
		out[k] = v
	}

	if opts.ProxyURL != "" {
		put("proxy", httptarget.RedactPassword(opts.ProxyURL))
	}
	if opts.InsecureSkipVerify {
		put("http-insecure", "true")
	}
	if v := version.Format(opts.HTTPVersion); v != "" {
		put(version.Key, v)
	}
	if !opts.FollowRedirects {
		put("followredirects", "false")
	}
	if limit, ok := opts.MaxRedirects.Get(); ok && limit != DefaultMaxRedirects {
		put("max-redirects", strconv.Itoa(limit))
	}
	if len(opts.RootCAs) > 0 {
		for _, p := range opts.RootCAs {
			if strings.ContainsAny(p, ",; \t\r\n") {
				nonReplayable = true
			}
		}
		put("http-root-cas", strings.Join(opts.RootCAs, ","))
		if opts.RootMode != "" && opts.RootMode != tlsconfig.RootModeReplace {
			put("http-root-mode", string(opts.RootMode))
		}
	}
	if opts.ClientCert != "" {
		put("http-client-cert", opts.ClientCert)
	}
	if opts.ClientKey != "" {
		put("http-client-key", opts.ClientKey)
	}
	if isWS {
		if v, ok := opts.WSCompression.Get(); ok {
			put("ws-compression", strconv.FormatBool(v))
		}
	}
	if fwd := opts.ForwardCredentials.SettingValue(); fwd != "" {
		put("forward-credentials-on-redirect", fwd)
	}

	return out, nonReplayable
}

func wsStepsNonReplayable(ws *restfile.WebSocketRequest) bool {
	if ws == nil {
		return false
	}
	for _, st := range ws.Steps {
		if st.Type == restfile.WebSocketStepSendFile {
			return true
		}
	}
	return false
}
