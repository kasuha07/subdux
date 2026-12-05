// Package mcpoauth implements Subdux's bounded public-client MCP authorization
// service. Human sessions authorize grants; opaque MCP tokens never authenticate
// REST requests. All state survives process restarts and secrets are hashed.
package mcpoauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kasuha07/subdux/internal/model"
	"github.com/kasuha07/subdux/internal/service/outbound"
	"github.com/kasuha07/subdux/internal/service/userstatus"
	"gorm.io/gorm"
)

const (
	RequestTTL = 10 * time.Minute
	CodeTTL    = time.Minute
	AccessTTL  = 15 * time.Minute
	GrantTTL   = 30 * 24 * time.Hour
)

type ProtocolError struct {
	Code        string
	Description string
}

func (e *ProtocolError) Error() string       { return e.Description }
func problem(code, description string) error { return &ProtocolError{code, description} }

type Service struct {
	db     *gorm.DB
	client *http.Client
}

func NewService(db *gorm.DB) *Service {
	// CIMD is unauthenticated, attacker-controlled input. Always use the strict
	// default egress policy, even when administrators relax notification SSRF.
	client := outbound.NewSafeOutboundHTTPClient(nil, 5*time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Service{db: db, client: client}
}

func (s *Service) WithContext(ctx context.Context) *Service {
	clone := *s
	clone.db = s.db.WithContext(ctx)
	return &clone
}

// Issuer comes only from the administrator-configured site URL, never Host or
// forwarded headers. HTTP is allowed solely for local development.
func (s *Service) Issuer() (string, error) {
	var setting model.SystemSetting
	if err := s.db.Where("key = ?", "site_url").Take(&setting).Error; err != nil {
		return "", problem("temporarily_unavailable", "configure the public site URL to enable MCP OAuth")
	}
	u, err := url.Parse(strings.TrimSpace(setting.Value))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname()))) {
		return "", problem("temporarily_unavailable", "MCP OAuth requires an HTTPS site origin (HTTP loopback is allowed for development)")
	}
	// The issuer is an exact OAuth identity. Preserve an explicitly configured
	// default port so existing clients keep the issuer they originally trusted.
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

func (s *Service) Resource() (string, error) {
	issuer, err := s.Issuer()
	if err != nil {
		return "", err
	}
	return issuer + "/mcp", nil
}

func stripDefaultPort(scheme, host string) string {
	h, port, err := net.SplitHostPort(host)
	if err != nil {
		return strings.ToLower(host)
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		if strings.Contains(h, ":") {
			return "[" + strings.ToLower(h) + "]"
		}
		return strings.ToLower(h)
	}
	return strings.ToLower(host)
}

// resourceVariants keeps persisted bindings compatible across versions that
// retained or omitted an explicit default port. Only the port varies; scheme,
// host and the exact MCP path remain bound to this server.
func resourceVariants(resource string) []string {
	result := []string{resource}
	u, err := url.Parse(resource)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return result
	}
	if normalized := stripDefaultPort(u.Scheme, u.Host); normalized != u.Host {
		u.Host = normalized
	} else if u.Port() == "" {
		port := "443"
		if u.Scheme == "http" {
			port = "80"
		}
		u.Host = net.JoinHostPort(u.Hostname(), port)
	} else {
		return result
	}
	return append(result, u.String())
}

// resolveResource accepts either an omitted resource (common in MCP 2025-03-26
// and generic OAuth2 clients) or a normalized URI matching this server's MCP
// endpoint or origin, always canonicalizing to issuer+"/mcp". Any foreign
// origin or unrelated path is rejected with invalid_target.
func (s *Service) resolveResource(raw string) (string, error) {
	issuer, err := s.Issuer()
	if err != nil {
		return "", err
	}
	canonical := issuer + "/mcp"
	issuerURL, _ := url.Parse(issuer)
	normalizedIssuer := issuerURL.Scheme + "://" + stripDefaultPort(issuerURL.Scheme, issuerURL.Host)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return canonical, nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", problem("invalid_target", "resource must match this MCP server")
	}
	scheme := strings.ToLower(u.Scheme)
	host := stripDefaultPort(scheme, u.Host)
	path := strings.TrimRight(u.Path, "/")
	normalized := scheme + "://" + host + path
	if normalized == normalizedIssuer+"/mcp" || normalized == normalizedIssuer {
		return canonical, nil
	}
	return "", problem("invalid_target", "resource must match this MCP server")
}

func secret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func isLoopback(host string) bool {
	h := strings.ToLower(host)
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func active(db *gorm.DB, userID uint) error {
	if err := userstatus.EnsureActive(db, userID); err != nil {
		return problem("invalid_grant", "the authorization is no longer valid")
	}
	return nil
}

// Cleanup retains used refresh tokens for the entire grant lifetime so replay
// still revokes the token family. Expired clients/requests are bounded too.
func (s *Service) Cleanup(now time.Time) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at < ?", now.Add(-time.Hour)).Delete(&model.MCPOAuthRequest{}).Error; err != nil {
			return err
		}
		if err := tx.Where("expires_at < ?", now.Add(-time.Hour)).Delete(&model.MCPOAuthToken{}).Error; err != nil {
			return err
		}
		if err := tx.Where("expires_at < ?", now.Add(-time.Hour)).Delete(&model.MCPOAuthGrant{}).Error; err != nil {
			return err
		}
		// Only orphaned DCR clients may be removed; a long-lived CIMD client can
		// be refreshed on demand. Grants and pending requests remain authoritative.
		return tx.Where("created_at < ? AND id NOT IN (?) AND id NOT IN (?)", now.Add(-GrantTTL),
			tx.Model(&model.MCPOAuthGrant{}).Select("client_id"), tx.Model(&model.MCPOAuthRequest{}).Select("client_id")).Delete(&model.MCPOAuthClient{}).Error
	})
}

func (s *Service) StartCleanupLoop(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.WithContext(ctx).Cleanup(time.Now())
			}
		}
	}()
}
