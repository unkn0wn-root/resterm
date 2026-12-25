package curl

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type segState struct {
	m       string
	exp     bool
	hdr     http.Header
	flagHdr http.Header
	body    *bodyBuilder
	url     string
	usr     string
	zip     bool
	get     bool
	set     map[string]string
	warn    *WarningCollector
}

type Res struct {
	Req  *restfile.Request
	Warn []string
}

var errMissingURL = errors.New("curl command missing URL")

func normCmdRes(cmd *Cmd) ([]Res, error) {
	if len(cmd.Segs) == 0 {
		return nil, errMissingURL
	}

	out := make([]Res, 0, len(cmd.Segs))
	for _, seg := range cmd.Segs {
		item, err := normSegRes(seg)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

func normSegRes(seg Seg) (Res, error) {
	req, warn, err := normSeg(seg)
	if err != nil {
		return Res{}, err
	}
	return Res{Req: req, Warn: warn}, nil
}

func normSeg(seg Seg) (*restfile.Request, []string, error) {
	st := &segState{
		m:       "GET",
		hdr:     make(http.Header),
		flagHdr: make(http.Header),
		body:    newBodyBuilder(),
		set:     map[string]string{},
		warn:    newWarningCollector(),
	}
	st.warn.UnknownFlags(seg.Unk)

	for _, it := range seg.Items {
		if it.IsOpt {
			if err := applyOpt(st, it.Opt); err != nil {
				return nil, nil, err
			}
		} else {
			if err := st.setURL(it.Pos); err != nil {
				return nil, nil, err
			}
		}
	}

	for k, v := range st.flagHdr {
		if _, ok := st.hdr[k]; !ok {
			st.hdr[k] = v
		}
	}

	if st.url == "" {
		return nil, nil, errMissingURL
	}

	if st.get {
		if err := applyGet(st); err != nil {
			return nil, nil, err
		}
	}

	if st.body.used() && !st.exp && strings.EqualFold(st.m, "GET") {
		st.m = "POST"
	}

	req := &restfile.Request{Method: st.m}
	if err := st.body.apply(req, st.hdr); err != nil {
		return nil, nil, err
	}

	req.URL = sanitizeURL(st.url)
	if len(st.hdr) > 0 {
		req.Headers = st.hdr
	}

	if st.zip {
		if req.Headers == nil {
			req.Headers = make(http.Header)
		}
		if req.Headers.Get(headerAcceptEncoding) == "" {
			req.Headers.Set(headerAcceptEncoding, acceptEncodingDefault)
		}
	}

	applyUser(req, st.usr)
	applySettings(req, st.set)
	return req, st.warn.List(), nil
}

func applyOpt(st *segState, opt Opt) error {
	def := defs[opt.Key]
	if def == nil || def.fn == nil {
		return nil
	}
	return def.fn(st, opt.Val)
}

func (st *segState) setURL(val string) error {
	if st.url != "" {
		// The value can be a token, as after -H without quotes.
		return errors.New("curl command has a second URL. Use one curl command per URL")
	}
	st.url = val
	return nil
}

func applyGet(st *segState) error {
	if !st.body.used() {
		return nil
	}

	q, err := st.body.query()
	if err != nil {
		return err
	}
	st.url = addQuery(st.url, q)
	st.body = newBodyBuilder()
	return nil
}

func addQuery(raw, q string) string {
	if q == "" {
		return raw
	}

	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		sep := "?"
		if strings.Contains(raw, "?") {
			sep = "&"
		}
		return raw + sep + q
	}
	if u.RawQuery != "" {
		u.RawQuery = u.RawQuery + "&" + q
	} else {
		u.RawQuery = q
	}
	return u.String()
}

func applySettings(req *restfile.Request, set map[string]string) {
	if req == nil || len(set) == 0 {
		return
	}
	if req.Settings == nil {
		req.Settings = make(map[string]string, len(set))
	}
	maps.Copy(req.Settings, set)
}

func applyUser(req *restfile.Request, usr string) {
	if req == nil || strings.TrimSpace(usr) == "" {
		return
	}
	if req.Headers != nil && req.Headers.Get(headerAuthorization) != "" {
		return
	}

	user, pass, _ := strings.Cut(usr, ":")
	if _, okU := directive.FieldValue(user); okU {
		if _, okP := directive.FieldValue(pass); okP {
			req.Metadata.Auth = &restfile.AuthSpec{
				Type: restfile.AuthBasic,
				Params: map[string]string{
					"username": user,
					"password": pass,
				},
			}
			return
		}
	}
	if req.Headers == nil {
		req.Headers = make(http.Header)
	}
	// RFC 7617 always encodes userid ":" password, even when password is empty.
	req.Headers.Set(headerAuthorization, buildBasicAuthHeader(user+":"+pass))
}
