package httpx

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
)

// requestJar tracks cookies set during this request's redirect chain
// separately from cookies already in the session.
type requestJar struct {
	session http.CookieJar
	own     http.CookieJar
	ownOnly bool
	sent    *SentRequest
}

func newRequestJar(opts Options, sent *SentRequest) *requestJar {
	own, _ := cookiejar.New(nil)
	return &requestJar{session: opts.CookieJar, own: own, ownOnly: opts.OwnCookies, sent: sent}
}

func (j *requestJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.session.SetCookies(u, cookies)
	j.own.SetCookies(u, cookies)
}

func (j *requestJar) Cookies(u *url.URL) []*http.Cookie {
	own := j.own.Cookies(u)
	if j.ownOnly {
		return own
	}
	all := j.session.Cookies(u)
	for _, c := range all {
		if !slices.ContainsFunc(own, func(o *http.Cookie) bool { return o.Name == c.Name && o.Value == c.Value }) {
			j.sent.NonReplayable = true
		}
	}
	return all
}
