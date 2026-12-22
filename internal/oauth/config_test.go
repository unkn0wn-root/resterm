package oauth

import "testing"

func TestConfigValidate(t *testing.T) {
	const url = "https://auth.test/token"
	assertion := map[string]string{"client-assertion": "jwt"}
	for name, tt := range map[string]struct {
		cfg  Config
		want string
	}{
		"client credentials":             {cfg: Config{TokenURL: url, ClientID: "id"}},
		"client assertion":               {cfg: Config{TokenURL: url, Extra: assertion}},
		"password without a client":      {cfg: Config{TokenURL: url, GrantType: "Password"}},
		"default grant without a client": {cfg: Config{TokenURL: url}, want: "@auth oauth2 requires client_id"},
		"blank client":                   {cfg: Config{TokenURL: url, ClientID: " "}, want: "@auth oauth2 requires client_id"},
		"authorization code with an assertion": {
			cfg:  Config{TokenURL: url, GrantType: GrantAuthorizationCode, Extra: assertion},
			want: "@auth oauth2 requires client_id",
		},
		"no token URL": {
			cfg:  Config{ClientID: "id"},
			want: "@auth oauth2 requires token_url (include it once per cache_key to seed the cache)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var got string
			if err := tt.cfg.Validate(); err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Fatalf("Validate() = %q, want %q", got, tt.want)
			}
		})
	}
}
