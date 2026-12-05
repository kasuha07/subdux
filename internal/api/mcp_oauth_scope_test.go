package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/kasuha07/subdux/internal/model"
	"gorm.io/gorm"
)

func TestMCPOAuthWritableGrantUpdateIsIdempotent(t *testing.T) {
	e, db, user, human := oauthFixture(t)
	_ = oauthRouteToken(t, e, human, true)
	var grant model.MCPOAuthGrant
	if err := db.Where("user_id = ?", user.ID).Take(&grant).Error; err != nil {
		t.Fatal(err)
	}
	path := "/api/mcp/oauth/grants/" + strconv.Itoa(int(grant.ID))
	rec := oauthRequest(t, e, http.MethodPut, path, human, "application/json", []byte(`{"allow_write":true}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scope":"read write"`) {
		t.Fatalf("ticket-free writable grant update: status %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestMCPOAuthGrantScopeNoOpPreservesConcurrentDowngrade(t *testing.T) {
	e, db, user, human := oauthFixture(t)
	_ = oauthRouteToken(t, e, human, true)
	var grant model.MCPOAuthGrant
	if err := db.Where("user_id = ?", user.ID).Take(&grant).Error; err != nil {
		t.Fatal(err)
	}
	// Interleave a completed downgrade after the handler reads write access.
	// A repeated request must not write that stale permission back to the DB.
	interleaved := false
	const callback = "test:interleave_mcp_grant_downgrade"
	if err := db.Callback().Query().After("gorm:after_query").Register(callback, func(tx *gorm.DB) {
		if interleaved || tx.Statement.Schema == nil || tx.Statement.Schema.Name != "MCPOAuthGrant" {
			return
		}
		interleaved = true
		if err := db.Session(&gorm.Session{NewDB: true}).Model(&model.MCPOAuthGrant{}).Where("id = ?", grant.ID).Update("scopes", "read").Error; err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callback) })
	path := "/api/mcp/oauth/grants/" + strconv.Itoa(int(grant.ID))
	rec := oauthRequest(t, e, http.MethodPut, path, human, "application/json", []byte(`{"allow_write":true}`))
	if !interleaved {
		t.Fatal("concurrent downgrade was not exercised")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("ticket-free repeated update: status %d, body %s", rec.Code, rec.Body.String())
	}
	if err := db.Where("id = ?", grant.ID).Take(&grant).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(grant.Scopes, "write") {
		t.Fatal("ticket-free request restored write access after concurrent downgrade")
	}
}
