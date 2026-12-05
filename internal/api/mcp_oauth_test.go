package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/kasuha07/subdux/internal/api/apimw"
	"github.com/kasuha07/subdux/internal/model"
	"github.com/kasuha07/subdux/internal/pkg"
	"github.com/kasuha07/subdux/internal/service/mcpoauth"
	servicereauth "github.com/kasuha07/subdux/internal/service/reauth"
	"github.com/kasuha07/subdux/internal/service/serviceutil"
	"github.com/labstack/echo/v4"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

func oauthRequest(t *testing.T, e *echo.Echo, method, path, token, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	if path == "/mcp" && method == "POST" {
		var message map[string]interface{}
		if err := json.Unmarshal(body, &message); err != nil {
			t.Fatal(err)
		}
		params, ok := message["params"].(map[string]interface{})
		if !ok {
			params = map[string]interface{}{}
			message["params"] = params
		}
		params["_meta"] = map[string]interface{}{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "test-client", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]interface{}{},
		}
		var err error
		body, err = json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if path == "/mcp" {
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		var message struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		_ = json.Unmarshal(body, &message)
		req.Header.Set("Mcp-Method", message.Method)
		if message.Params.Name != "" {
			req.Header.Set("Mcp-Name", message.Params.Name)
		}
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func oauthFixture(t *testing.T) (*echo.Echo, *gorm.DB, model.User, string) {
	t.Helper()
	db := newMCPRouteTestDB(t)
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.MCPOAuthClient{}, &model.MCPOAuthRequest{}, &model.MCPOAuthGrant{}, &model.MCPOAuthToken{},
		&model.RefreshToken{}, &model.PasskeyCredential{}, &model.OIDCConnection{}, &model.UserBackupCode{}); err != nil {
		t.Fatal(err)
	}
	user := createMCPRouteTestUser(t, db)
	// Approval requires a step-up ticket, which is minted through the real
	// password reauth endpoint, so the fixture user needs a genuine hash.
	hashed, err := bcrypt.GenerateFromPassword([]byte(reauthGateTestPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&user).Update("password", string(hashed)).Error; err != nil {
		t.Fatal(err)
	}
	enableMCPRoute(t, db)
	if err := db.Create(&model.SystemSetting{Key: "site_url", Value: "https://subdux.example"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := pkg.InitJWTSecret(db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e := echo.New()
	NewApp(ctx, db, serviceutil.NewBackgroundTaskMonitor()).Mount(e)
	token, err := pkg.GenerateAccessToken(user.ID, user.Username, user.Email, user.Role)
	if err != nil {
		t.Fatal(err)
	}
	return e, db, user, token
}

type oauthInteraction struct {
	client      mcpoauth.ClientMetadata
	verifier    string
	params      url.Values
	requestPath string
}

// oauthBegin registers a client, starts an authorization request and binds it
// to the human session, stopping at the consent decision.
func oauthBegin(t *testing.T, e *echo.Echo, human string) oauthInteraction {
	t.Helper()
	rec := oauthRequest(t, e, "POST", "/oauth/register", "", "application/json", []byte(`{"client_name":"Verified test fixture","redirect_uris":["http://127.0.0.1/callback"],"token_endpoint_auth_method":"none"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("register status %d", rec.Code)
	}
	var client mcpoauth.ClientMetadata
	if err := json.Unmarshal(rec.Body.Bytes(), &client); err != nil {
		t.Fatal(err)
	}
	verifier := oauth2.GenerateVerifier()
	params := url.Values{"response_type": {"code"}, "client_id": {client.ClientID}, "redirect_uri": {"http://127.0.0.1:5555/callback"}, "resource": {"https://subdux.example/mcp"}, "scope": {"read write"}, "state": {"fixture-state"}, "code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "code_challenge_method": {"S256"}}
	rec = oauthRequest(t, e, "GET", "/oauth/authorize?"+params.Encode(), "", "", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize status %d", rec.Code)
	}
	location, _ := url.Parse(rec.Header().Get("Location"))
	requestPath := "/api/mcp/oauth/requests/" + location.Query().Get("request")
	rec = oauthRequest(t, e, "GET", requestPath, human, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("consent status %d", rec.Code)
	}
	return oauthInteraction{client, verifier, params, requestPath}
}

func oauthDecide(t *testing.T, e *echo.Echo, human, requestPath string, approve, write bool, ticket string) *httptest.ResponseRecorder {
	t.Helper()
	decision, _ := json.Marshal(map[string]bool{"approve": approve, "allow_write": write})
	req := httptest.NewRequest("POST", requestPath, bytes.NewReader(decision))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+human)
	if ticket != "" {
		req.Header.Set(apimw.ReauthTicketHeader, ticket)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func oauthRouteToken(t *testing.T, e *echo.Echo, human string, write bool) *mcpoauth.TokenResponse {
	t.Helper()
	interaction := oauthBegin(t, e, human)
	ticket := mintReauthTicket(t, e, human, servicereauth.ReauthOperationAuthorizeMCPClient)
	rec := oauthDecide(t, e, human, interaction.requestPath, true, write, ticket)
	if rec.Code != http.StatusOK {
		t.Fatalf("decision status %d: %s", rec.Code, rec.Body.String())
	}
	return oauthExchange(t, e, interaction, rec)
}

func oauthExchange(t *testing.T, e *echo.Echo, interaction oauthInteraction, decision *httptest.ResponseRecorder) *mcpoauth.TokenResponse {
	t.Helper()
	var response struct {
		RedirectURI string `json:"redirect_uri"`
	}
	if err := json.Unmarshal(decision.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	redirect, _ := url.Parse(response.RedirectURI)
	if redirect.Query().Get("iss") != "https://subdux.example" || redirect.Query().Get("state") != "fixture-state" {
		t.Fatal("issuer/state lost")
	}
	params := url.Values{"grant_type": {"authorization_code"}, "client_id": {interaction.client.ClientID}, "redirect_uri": {interaction.params.Get("redirect_uri")}, "resource": {interaction.params.Get("resource")}, "code": {redirect.Query().Get("code")}, "code_verifier": {interaction.verifier}}
	rec := oauthRequest(t, e, "POST", "/oauth/token", "", "application/x-www-form-urlencoded", []byte(params.Encode()))
	if rec.Code != http.StatusOK {
		t.Fatalf("token status %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("tokens could be cached")
	}
	var result mcpoauth.TokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return &result
}

func TestMCPOAuthRoutesDiscoveryAccessAndRevocation(t *testing.T) {
	e, db, user, human := oauthFixture(t)
	for _, path := range []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/mcp",
		"/.well-known/openid-configuration",
		"/.well-known/openid-configuration/mcp",
	} {
		rec := oauthRequest(t, e, "GET", path, "", "", nil)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "https://subdux.example") {
			t.Fatal("discovery failed", path)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "*" || rec.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("unexpected CORS headers on %s: origin=%q creds=%q", path, rec.Header().Get("Access-Control-Allow-Origin"), rec.Header().Get("Access-Control-Allow-Credentials"))
		}
		if strings.Contains(path, "oauth-protected-resource") && !strings.Contains(rec.Body.String(), `"write"`) {
			t.Fatalf("resource metadata missing write scope: %s", rec.Body.String())
		}
		opt := oauthRequest(t, e, "OPTIONS", path, "", "", nil)
		if opt.Code != http.StatusNoContent || opt.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("CORS preflight failed on %s: status=%d", path, opt.Code)
		}
	}
	rec := oauthRequest(t, e, "GET", "/mcp", "", "", nil)
	if rec.Code != 401 || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "resource_metadata=") || strings.Contains(rec.Header().Get("WWW-Authenticate"), `scope="read"`) {
		t.Fatalf("unexpected OAuth discovery challenge: %q", rec.Header().Get("WWW-Authenticate"))
	}
	read := oauthRouteToken(t, e, human, false)
	rec = oauthRequest(t, e, "POST", "/mcp", read.AccessToken, "application/json", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "search_subscriptions") || !strings.Contains(rec.Body.String(), "securitySchemes") {
		t.Fatalf("OAuth MCP tool discovery failed: status %d, %s", rec.Code, rec.Body.String())
	}
	create := []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_subscription","arguments":{"idempotency_key":"oauth-write","name":"OAuth subscription","amount":12,"next_billing_date":"2026-11-01"}}}`)
	rec = oauthRequest(t, e, "POST", "/mcp", read.AccessToken, "application/json", create)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "insufficient_scope") || !strings.Contains(rec.Body.String(), "mcp/www_authenticate") {
		t.Fatal("read token did not reject writes with an OAuth challenge")
	}
	for _, path := range []string{"/api/auth/me", "/api/subscriptions", "/api/api-keys", "/api/admin/users", "/api/mcp/oauth/grants"} {
		rec = oauthRequest(t, e, "GET", path, read.AccessToken, "", nil)
		if rec.Code != 401 {
			t.Fatalf("OAuth token entered REST %s: %d", path, rec.Code)
		}
	}
	write := oauthRouteToken(t, e, human, true)
	for range 2 {
		rec = oauthRequest(t, e, "POST", "/mcp", write.AccessToken, "application/json", create)
		if rec.Code != 200 || strings.Contains(rec.Body.String(), `"isError":true`) || strings.Contains(rec.Body.String(), `"error":`) {
			t.Fatal("OAuth write or idempotent replay failed", rec.Body.String())
		}
	}
	var count int64
	if err := db.Model(&model.Subscription{}).Where("user_id = ?", user.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("write replay duplicated subscription", err)
	}
	var event model.AuditEvent
	if err := db.Where("user_id = ?", user.ID).Take(&event).Error; err != nil {
		t.Fatal(err)
	}
	if event.KeyID != 0 || event.KeyKind != "mcp_oauth" || event.OAuthGrantID == nil || event.OAuthClientID == "" {
		t.Fatal("OAuth audit attribution missing")
	}
	grantID := strconv.Itoa(int(*event.OAuthGrantID))
	rec = oauthRequest(t, e, "DELETE", "/api/mcp/oauth/grants/"+grantID, human, "", nil)
	if rec.Code != 204 {
		t.Fatal("grant revocation failed")
	}
	rec = oauthRequest(t, e, "POST", "/mcp", write.AccessToken, "application/json", []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
	if rec.Code != 401 {
		t.Fatal("revoked token remained valid")
	}
	// A human session is never an MCP access token.
	rec = oauthRequest(t, e, "POST", "/mcp", human, "application/json", []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`))
	if rec.Code != 401 {
		t.Fatal("human session accepted at MCP")
	}
}

func TestMCPOAuthMalformedRequestsAndDisabledBoundary(t *testing.T) {
	e, db, user, _ := oauthFixture(t)
	for _, test := range []struct{ path, body, content string }{
		{"/oauth/token", `{"grant_type":"authorization_code"}`, "application/json"},
		{"/oauth/token", "grant_type=authorization_code&grant_type=refresh_token", "application/x-www-form-urlencoded"},
		{"/oauth/register", "not JSON", "application/json"},
		{"/oauth/authorize?client_id=a&client_id=b", "", ""},
	} {
		method := "POST"
		if strings.HasPrefix(test.path, "/oauth/authorize") {
			method = "GET"
		}
		rec := oauthRequest(t, e, method, test.path, "", test.content, []byte(test.body))
		if rec.Code != 400 {
			t.Fatalf("malformed request status %d", rec.Code)
		}
	}
	key := createMCPRouteAPIKey(t, db, user)
	req := httptest.NewRequest("GET", "/api/mcp/oauth/grants", nil)
	req.Header.Set("X-API-Key", key)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatal("machine key could manage OAuth grants")
	}
	if err := db.Model(&model.SystemSetting{}).Where("key = ?", "mcp_enabled").Update("value", "false").Error; err != nil {
		t.Fatal(err)
	}
	rec = oauthRequest(t, e, "GET", "/.well-known/oauth-authorization-server", "", "", nil)
	if rec.Code != 404 {
		t.Fatal("disabled MCP advertised OAuth")
	}
}

func TestMCPOAuthApprovalRequiresReauthTicket(t *testing.T) {
	e, db, user, human := oauthFixture(t)

	interaction := oauthBegin(t, e, human)
	for name, ticket := range map[string]string{
		"missing ticket":         "",
		"wrong-operation ticket": mintReauthTicket(t, e, human, servicereauth.ReauthOperationCreateAPIKey),
	} {
		rec := oauthDecide(t, e, human, interaction.requestPath, true, true, ticket)
		if rec.Code != http.StatusBadRequest || !hasErrorCodeForMessage(rec.Body.String(), "re-authentication required") {
			t.Fatalf("%s: status %d, body %s; want re-authentication required", name, rec.Code, rec.Body.String())
		}
	}
	var undecided int64
	if err := db.Model(&model.MCPOAuthRequest{}).Where("user_id = ? AND decided_at IS NULL", user.ID).Count(&undecided).Error; err != nil || undecided != 1 {
		t.Fatalf("refused approval decided the request: count %d, err %v", undecided, err)
	}

	ticket := mintReauthTicket(t, e, human, servicereauth.ReauthOperationAuthorizeMCPClient)
	rec := oauthDecide(t, e, human, interaction.requestPath, true, true, ticket)
	if rec.Code != http.StatusOK {
		t.Fatalf("approval with ticket status %d: %s", rec.Code, rec.Body.String())
	}
	if tokens := oauthExchange(t, e, interaction, rec); !strings.Contains(tokens.Scope, "write") {
		t.Fatalf("approved scopes = %q, want write", tokens.Scope)
	}

	// The ticket is single-use: it cannot approve a second interaction.
	second := oauthBegin(t, e, human)
	rec = oauthDecide(t, e, human, second.requestPath, true, false, ticket)
	if rec.Code != http.StatusBadRequest || !hasErrorCodeForMessage(rec.Body.String(), "re-authentication required") {
		t.Fatalf("reused ticket status %d, body %s", rec.Code, rec.Body.String())
	}

	// Denying issues nothing, so it never needs step-up.
	rec = oauthDecide(t, e, human, second.requestPath, false, false, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Fatalf("deny status %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestMCPOAuthGrantsRevokedByLogoutAll(t *testing.T) {
	e, db, user, human := oauthFixture(t)
	tokens := oauthRouteToken(t, e, human, true)
	pending := oauthBegin(t, e, human)
	ticket := mintReauthTicket(t, e, human, servicereauth.ReauthOperationAuthorizeMCPClient)
	approved := oauthDecide(t, e, human, pending.requestPath, true, false, ticket)
	if approved.Code != http.StatusOK {
		t.Fatalf("pending approval status %d", approved.Code)
	}

	rec := oauthRequest(t, e, "POST", "/api/auth/logout-all", human, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout-all status %d: %s", rec.Code, rec.Body.String())
	}

	rec = oauthRequest(t, e, "POST", "/mcp", tokens.AccessToken, "application/json", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("MCP access token survived logout-all: %d", rec.Code)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {pending.client.ClientID}, "refresh_token": {tokens.RefreshToken}, "resource": {"https://subdux.example/mcp"}}
	rec = oauthRequest(t, e, "POST", "/oauth/token", "", "application/x-www-form-urlencoded", []byte(refresh.Encode()))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("MCP refresh token survived logout-all: %d", rec.Code)
	}
	// An authorization code issued before logout-all can no longer be exchanged.
	var response struct {
		RedirectURI string `json:"redirect_uri"`
	}
	if err := json.Unmarshal(approved.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	redirect, _ := url.Parse(response.RedirectURI)
	exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {pending.client.ClientID}, "redirect_uri": {pending.params.Get("redirect_uri")}, "resource": {pending.params.Get("resource")}, "code": {redirect.Query().Get("code")}, "code_verifier": {pending.verifier}}
	rec = oauthRequest(t, e, "POST", "/oauth/token", "", "application/x-www-form-urlencoded", []byte(exchange.Encode()))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("pending authorization code survived logout-all: %d", rec.Code)
	}
	var active int64
	if err := db.Model(&model.MCPOAuthGrant{}).Where("user_id = ? AND revoked_at IS NULL", user.ID).Count(&active).Error; err != nil || active != 0 {
		t.Fatalf("active grants after logout-all = %d, err %v", active, err)
	}
}

func TestMCPOAuthGrantScopeUpdateAndStreamableHTTPCompatibility(t *testing.T) {
	e, db, user, human := oauthFixture(t)
	tokens := oauthRouteToken(t, e, human, false)

	// Streamable HTTP SSE probe (GET /mcp with Accept: text/event-stream, no Content-Type)
	// and DELETE /mcp return 405 Method Not Allowed with Allow: POST.
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequest(method, "/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
		if method == http.MethodGet {
			req.Header.Set("Accept", "text/event-stream")
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("%s /mcp status=%d allow=%q, want 405 Allow: POST", method, rec.Code, rec.Header().Get("Allow"))
		}
	}

	var grant model.MCPOAuthGrant
	if err := db.Where("user_id = ?", user.ID).Take(&grant).Error; err != nil {
		t.Fatal(err)
	}
	grantPath := "/api/mcp/oauth/grants/" + strconv.Itoa(int(grant.ID))

	// Machine API key cannot update OAuth grants.
	apiKey := createMCPRouteAPIKey(t, db, user)
	keyReq := httptest.NewRequest(http.MethodPut, grantPath, bytes.NewReader([]byte(`{"allow_write":true}`)))
	keyReq.Header.Set("Content-Type", "application/json")
	keyReq.Header.Set("X-API-Key", apiKey)
	keyRec := httptest.NewRecorder()
	e.ServeHTTP(keyRec, keyReq)
	if keyRec.Code != http.StatusForbidden {
		t.Fatalf("API key updated OAuth grant: status %d", keyRec.Code)
	}

	// Escalating read-only -> read-write requires update_mcp_oauth_grant reauth ticket.
	for name, ticket := range map[string]string{
		"missing ticket":         "",
		"wrong-operation ticket": mintReauthTicket(t, e, human, servicereauth.ReauthOperationAuthorizeMCPClient),
	} {
		req := httptest.NewRequest(http.MethodPut, grantPath, bytes.NewReader([]byte(`{"allow_write":true}`)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+human)
		if ticket != "" {
			req.Header.Set(apimw.ReauthTicketHeader, ticket)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || !hasErrorCodeForMessage(rec.Body.String(), "re-authentication required") {
			t.Fatalf("%s: status %d, body %s", name, rec.Code, rec.Body.String())
		}
	}

	// Escalating with a valid ticket enables writes immediately on the existing token.
	ticket := mintReauthTicket(t, e, human, servicereauth.ReauthOperationUpdateMCPGrant)
	req := httptest.NewRequest(http.MethodPut, grantPath, bytes.NewReader([]byte(`{"allow_write":true}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+human)
	req.Header.Set(apimw.ReauthTicketHeader, ticket)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"read write"`) {
		t.Fatalf("upgrade grant failed: status %d, body %s", rec.Code, rec.Body.String())
	}

	create := []byte(`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"create_subscription","arguments":{"idempotency_key":"scope-upgrade-test","name":"Upgraded sub","amount":15,"next_billing_date":"2026-11-01"}}}`)
	rec = oauthRequest(t, e, "POST", "/mcp", tokens.AccessToken, "application/json", create)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"isError":true`) {
		t.Fatalf("upgraded token write failed: %s", rec.Body.String())
	}

	// Downgrading read-write -> read-only requires no reauth ticket and immediately blocks writes.
	req = httptest.NewRequest(http.MethodPut, grantPath, bytes.NewReader([]byte(`{"allow_write":false}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+human)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "write") {
		t.Fatalf("downgrade grant failed: status %d, body %s", rec.Code, rec.Body.String())
	}
	create2 := []byte(`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"create_subscription","arguments":{"idempotency_key":"scope-downgrade-test","name":"Blocked sub","amount":15,"next_billing_date":"2026-11-01"}}}`)
	rec = oauthRequest(t, e, "POST", "/mcp", tokens.AccessToken, "application/json", create2)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "insufficient_scope") {
		t.Fatalf("downgraded token still allowed write: %s", rec.Body.String())
	}

	// Token endpoint accepts HTTP Basic auth with empty secret (common in OAuth2 SDKs),
	// while still rejecting non-empty client secrets.
	refreshBody := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.RefreshToken}}.Encode()
	badBasic := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(refreshBody))
	badBasic.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badBasic.SetBasicAuth(grant.ClientID, "unexpected-secret")
	badRec := httptest.NewRecorder()
	e.ServeHTTP(badRec, badBasic)
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), "invalid_client") {
		t.Fatalf("non-empty basic secret accepted: status %d, body %s", badRec.Code, badRec.Body.String())
	}

	okBasic := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(refreshBody))
	okBasic.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	okBasic.SetBasicAuth(grant.ClientID, "")
	okRec := httptest.NewRecorder()
	e.ServeHTTP(okRec, okBasic)
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), `"access_token"`) {
		t.Fatalf("empty-secret basic auth failed: status %d, body %s", okRec.Code, okRec.Body.String())
	}
}
