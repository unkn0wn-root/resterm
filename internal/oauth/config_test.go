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
		"unknown grant": {
			cfg:  Config{TokenURL: url, GrantType: "implicit"},
			want: "unsupported grant. Use client_credentials, password or authorization_code",
		},
		"client auth basic": {cfg: Config{TokenURL: url, ClientID: "id", ClientAuth: " BASIC "}},
		"client auth body":  {cfg: Config{TokenURL: url, ClientID: "id", ClientAuth: "Body"}},
		"client auth header": {
			cfg:  Config{TokenURL: url, ClientID: "id", ClientAuth: "Header"},
			want: "unsupported client_auth. Use basic or body",
		},
		"client auth none": {
			cfg:  Config{TokenURL: url, GrantType: GrantPassword, ClientAuth: "none"},
			want: "unsupported client_auth. Use basic or body",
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

func TestConfigClientAuth(t *testing.T) {
	for _, tt := range []struct {
		auth, secret, grant string
		want                string
	}{
		{auth: "", secret: "s", grant: GrantClientCredentials, want: ClientAuthBasic},
		{auth: "", secret: "", grant: GrantClientCredentials, want: ClientAuthBody},
		{auth: "basic", secret: "s", grant: GrantAuthorizationCode, want: ClientAuthBasic},
		{auth: "basic", secret: "", grant: GrantClientCredentials, want: ClientAuthBasic},
		{auth: "basic", secret: "", grant: GrantAuthorizationCode, want: ClientAuthBody},
		{auth: "body", secret: "s", grant: GrantPassword, want: ClientAuthBody},
		{auth: "body", secret: "", grant: GrantPassword, want: ClientAuthBody},
		{auth: "header", secret: "s", grant: GrantClientCredentials},
		{auth: "none", secret: "", grant: GrantAuthorizationCode},
	} {
		got, err := Config{ClientAuth: tt.auth, ClientSecret: tt.secret, GrantType: tt.grant}.clientAuth()
		if got != tt.want || (err != nil) != (tt.want == "") {
			t.Errorf("client_auth %q, secret %q, %s = %q, %v, want %q", tt.auth, tt.secret, tt.grant, got, err, tt.want)
		}
	}
}
