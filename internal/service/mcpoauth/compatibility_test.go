package mcpoauth

import (
	"net/url"
	"testing"

	"github.com/kasuha07/subdux/internal/model"
	"golang.org/x/oauth2"
)

func TestLoopbackRedirectMatchingPreservesScheme(t *testing.T) {
	for _, test := range []struct {
		registered string
		requested  string
		want       bool
	}{
		{"http://127.0.0.1/callback", "http://127.0.0.1:54321/callback", true},
		{"http://localhost/callback", "http://LOCALHOST:54321/callback", true},
		{"http://[::1]/callback", "http://[::1]:54321/callback", true},
		{"http://127.0.0.1/callback", "evilapp://127.0.0.1/callback", false},
		{"http://localhost/callback", "https://localhost/callback", false},
		{"http://127.0.0.1/callback", "http://localhost/callback", false},
		{"http://127.0.0.1/callback", "http://127.0.0.1:54321/other", false},
		{"http://127.0.0.1/callback?bind=one", "http://127.0.0.1:54321/callback?bind=two", false},
		{"cursor://anysphere.cursor-mcp/oauth/callback", "cursor://anysphere.cursor-mcp/oauth/callback", true},
		{"com.example.mcp:/oauth/callback", "com.example.mcp:/oauth/callback", true},
		{"cursor://anysphere.cursor-mcp/oauth/callback", "vscode://anysphere.cursor-mcp/oauth/callback", false},
	} {
		t.Run(test.requested, func(t *testing.T) {
			if got := redirectMatches(test.registered, test.requested); got != test.want {
				t.Fatalf("redirectMatches(%q, %q) = %v, want %v", test.registered, test.requested, got, test.want)
			}
		})
	}
}

func TestAuthorizationRejectsUnregisteredRedirectScheme(t *testing.T) {
	s, _, client := setup(t)
	if _, err := s.Begin(url.Values{
		"client_id":             {client.ClientID},
		"redirect_uri":          {"evilapp://127.0.0.1/callback"},
		"response_type":         {"code"},
		"code_challenge":        {oauth2.S256ChallengeFromVerifier(oauth2.GenerateVerifier())},
		"code_challenge_method": {"S256"},
	}); err == nil {
		t.Fatal("accepted an unregistered redirect scheme")
	}
}

func TestDefaultPortResourceCompatibility(t *testing.T) {
	for _, origin := range []struct {
		implicit string
		explicit string
	}{
		{"https://subdux.example", "https://subdux.example:443"},
		{"http://localhost", "http://localhost:80"},
		{"http://[::1]", "http://[::1]:80"},
	} {
		for _, site := range []string{origin.implicit, origin.explicit} {
			for _, stored := range []string{origin.implicit + "/mcp", origin.explicit + "/mcp"} {
				t.Run(site+"/stored="+stored, func(t *testing.T) {
					s, user, client := setup(t)
					if err := s.db.Model(&model.SystemSetting{}).Where("key = ?", "site_url").Update("value", site).Error; err != nil {
						t.Fatal(err)
					}
					if issuer, err := s.Issuer(); err != nil || issuer != site {
						t.Fatalf("issuer = %q, err = %v; want configured identity %q", issuer, err, site)
					}
					verifier := oauth2.GenerateVerifier()
					handle, err := s.Begin(url.Values{
						"client_id":             {client.ClientID},
						"redirect_uri":          {"http://127.0.0.1:54321/callback"},
						"response_type":         {"code"},
						"resource":              {origin.implicit + "/mcp/"},
						"code_challenge":        {oauth2.S256ChallengeFromVerifier(verifier)},
						"code_challenge_method": {"S256"},
					})
					if err != nil {
						t.Fatal(err)
					}
					// Requests and grants may have been persisted before default-port
					// normalization, or by a version that used the normalized form.
					if err := s.db.Model(&model.MCPOAuthRequest{}).Where("id = ?", hash(handle)).Update("resource", stored).Error; err != nil {
						t.Fatal(err)
					}
					if _, err := s.Consent(handle, user.ID); err != nil {
						t.Fatal(err)
					}
					redirect, err := s.Decide(handle, user.ID, true, false)
					if err != nil {
						t.Fatal(err)
					}
					u, err := url.Parse(redirect)
					if err != nil {
						t.Fatal(err)
					}
					if u.Query().Get("iss") != site {
						t.Fatal("authorization response changed the configured issuer")
					}
					token, err := s.Exchange(url.Values{
						"grant_type":    {"authorization_code"},
						"client_id":     {client.ClientID},
						"redirect_uri":  {"http://127.0.0.1:54321/callback"},
						"code":          {u.Query().Get("code")},
						"code_verifier": {verifier},
						"resource":      {origin.explicit + "/mcp"},
					})
					if err != nil {
						t.Fatal(err)
					}
					if err := s.db.Model(&model.MCPOAuthGrant{}).Where("user_id = ?", user.ID).Update("resource", stored).Error; err != nil {
						t.Fatal(err)
					}
					if _, err := s.ValidateToken(token.AccessToken); err != nil {
						t.Fatalf("persisted access token rejected: %v", err)
					}
					refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token.RefreshToken}}
					rotated, err := s.Exchange(refresh)
					if err != nil {
						t.Fatalf("persisted refresh token rejected: %v", err)
					}
					if _, err := s.ValidateToken(rotated.AccessToken); err != nil {
						t.Fatalf("rotated access token rejected: %v", err)
					}
					// Compatibility must not accept a different origin, port or path
					// in persisted credentials, even when the caller omits resource.
					for _, invalid := range []string{"https://foreign.example/mcp", origin.implicit + ":8081/mcp", origin.implicit + "/api", origin.implicit} {
						if err := s.db.Model(&model.MCPOAuthGrant{}).Where("user_id = ?", user.ID).Update("resource", invalid).Error; err != nil {
							t.Fatal(err)
						}
						if _, err := s.ValidateToken(rotated.AccessToken); err == nil {
							t.Fatalf("accepted access token bound to %q", invalid)
						}
						refresh.Set("refresh_token", rotated.RefreshToken)
						if _, err := s.Exchange(refresh); err == nil {
							t.Fatalf("accepted refresh token bound to %q", invalid)
						}
					}
				})
			}
		}
	}
}
