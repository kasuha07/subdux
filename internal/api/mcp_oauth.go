package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kasuha07/subdux/internal/api/apimw"
	"github.com/kasuha07/subdux/internal/api/httpx"
	"github.com/kasuha07/subdux/internal/service/mcpoauth"
	servicereauth "github.com/kasuha07/subdux/internal/service/reauth"
	systemsettings "github.com/kasuha07/subdux/internal/service/settings"
	"github.com/labstack/echo/v4"
)

type MCPOAuthHandler struct {
	Service  *mcpoauth.Service
	Settings *systemsettings.Service
	Reauth   *servicereauth.Service
}

func oauthHeaders(c echo.Context) {
	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().Header().Set("Pragma", "no-cache")
	c.Response().Header().Set("Referrer-Policy", "no-referrer")
}

func oauthError(c echo.Context, err error) error {
	oauthHeaders(c)
	var protocol *mcpoauth.ProtocolError
	if errors.As(err, &protocol) {
		status := http.StatusBadRequest
		if protocol.Code == "temporarily_unavailable" {
			status = http.StatusServiceUnavailable
		}
		return c.JSON(status, echo.Map{"error": protocol.Code, "error_description": protocol.Description})
	}
	return c.JSON(http.StatusInternalServerError, echo.Map{"error": "server_error", "error_description": "unable to process OAuth request"})
}

func uniqueOAuthParams(params url.Values) error {
	for _, values := range params {
		if len(values) != 1 {
			return &mcpoauth.ProtocolError{Code: "invalid_request", Description: "duplicate OAuth parameters are not accepted"}
		}
	}
	return nil
}

func oauthForm(c echo.Context) (url.Values, error) {
	mediaType, _, err := mime.ParseMediaType(c.Request().Header.Get(echo.HeaderContentType))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return nil, &mcpoauth.ProtocolError{Code: "invalid_request", Description: "content type must be application/x-www-form-urlencoded"}
	}
	var basicClientID string
	if authHeader := c.Request().Header.Get(echo.HeaderAuthorization); authHeader != "" {
		user, pass, ok := c.Request().BasicAuth()
		if !ok || pass != "" {
			return nil, &mcpoauth.ProtocolError{Code: "invalid_client", Description: "use a public client ID and PKCE without client authentication"}
		}
		unescaped, err := url.QueryUnescape(user)
		if err != nil {
			return nil, &mcpoauth.ProtocolError{Code: "invalid_client", Description: "invalid client ID encoding"}
		}
		basicClientID = unescaped
	}
	if err := c.Request().ParseForm(); err != nil {
		return nil, &mcpoauth.ProtocolError{Code: "invalid_request", Description: "invalid form body"}
	}
	params := c.Request().PostForm
	if err := uniqueOAuthParams(params); err != nil {
		return nil, err
	}
	if basicClientID != "" {
		if formClientID := params.Get("client_id"); formClientID != "" && formClientID != basicClientID {
			return nil, &mcpoauth.ProtocolError{Code: "invalid_client", Description: "conflicting client IDs"}
		}
		params.Set("client_id", basicClientID)
	}
	return params, nil
}

// IsPublicMCPOAuthPath reports whether path belongs to the public OAuth
// discovery, registration, token, or revocation endpoints that accept
// non-credentialed cross-origin requests from browser-based MCP clients.
func IsPublicMCPOAuthPath(path string) bool {
	switch path {
	case "/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/mcp",
		"/.well-known/openid-configuration",
		"/.well-known/openid-configuration/mcp",
		"/oauth/register",
		"/oauth/token",
		"/oauth/revoke":
		return true
	default:
		return false
	}
}

func oauthPublicCORSMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set(echo.HeaderAccessControlAllowOrigin, "*")
		h.Set(echo.HeaderAccessControlAllowMethods, "GET, POST, OPTIONS")
		h.Set(echo.HeaderAccessControlAllowHeaders, "Content-Type, Authorization, Accept, MCP-Protocol-Version")
		h.Set(echo.HeaderAccessControlMaxAge, "600")
		if c.Request().Method == http.MethodOptions {
			return c.NoContent(http.StatusNoContent)
		}
		return next(c)
	}
}

func (h *MCPOAuthHandler) Mount(e *echo.Echo, settings *systemsettings.Service) {
	gate := apimw.MCPEnabledMiddleware(settings)
	body := apimw.RequestBodyLimitMiddleware(64<<10, nil)
	noContent := func(c echo.Context) error { return c.NoContent(http.StatusNoContent) }

	for _, path := range []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
	} {
		e.GET(path, h.ResourceMetadata, gate, oauthPublicCORSMiddleware)
		e.OPTIONS(path, noContent, gate, oauthPublicCORSMiddleware)
	}
	for _, path := range []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/mcp",
		"/.well-known/openid-configuration",
		"/.well-known/openid-configuration/mcp",
	} {
		e.GET(path, h.ServerMetadata, gate, oauthPublicCORSMiddleware)
		e.OPTIONS(path, noContent, gate, oauthPublicCORSMiddleware)
	}
	e.GET("/oauth/authorize", h.Authorize, gate, apimw.AuthIPRateLimit(30, time.Minute))
	e.POST("/oauth/register", h.Register, gate, oauthPublicCORSMiddleware, body, apimw.AuthIPRateLimit(10, time.Minute))
	e.OPTIONS("/oauth/register", noContent, gate, oauthPublicCORSMiddleware)
	e.POST("/oauth/token", h.Token, gate, oauthPublicCORSMiddleware, body, apimw.AuthIPRateLimit(120, time.Minute))
	e.OPTIONS("/oauth/token", noContent, gate, oauthPublicCORSMiddleware)
	e.POST("/oauth/revoke", h.RevokeToken, gate, oauthPublicCORSMiddleware, body, apimw.AuthIPRateLimit(60, time.Minute))
	e.OPTIONS("/oauth/revoke", noContent, gate, oauthPublicCORSMiddleware)
}

func (h *MCPOAuthHandler) RegisterRoutes(g RouteGroups) {
	gate := apimw.MCPEnabledMiddleware(h.Settings)
	g.HumanProtected.GET("/mcp/oauth/info", h.Info)
	g.HumanProtected.GET("/mcp/oauth/requests/:request", h.Consent, gate)
	g.HumanProtected.POST("/mcp/oauth/requests/:request", h.Decide, gate)
	g.HumanProtected.GET("/mcp/oauth/grants", h.Grants)
	g.HumanProtected.PUT("/mcp/oauth/grants/:id", h.UpdateGrant)
	g.HumanProtected.DELETE("/mcp/oauth/grants/:id", h.RevokeGrant)
}

func (h *MCPOAuthHandler) Info(c echo.Context) error {
	oauthHeaders(c)
	enabled, err := h.Settings.IsMCPEnabled()
	if err != nil {
		return oauthHumanError(c, err)
	}
	issuer, err := h.Service.WithContext(c.Request().Context()).Issuer()
	endpoint := ""
	if err == nil {
		endpoint = issuer + "/mcp"
	}
	return c.JSON(http.StatusOK, echo.Map{"enabled": enabled, "configured": err == nil, "url": endpoint})
}

func (h *MCPOAuthHandler) ResourceMetadata(c echo.Context) error {
	oauthHeaders(c)
	issuer, err := h.Service.WithContext(c.Request().Context()).Issuer()
	if err != nil {
		return oauthError(c, err)
	}
	return c.JSON(http.StatusOK, echo.Map{
		"resource": issuer + "/mcp", "authorization_servers": []string{issuer},
		"scopes_supported": []string{"read", "write", "offline_access"}, "bearer_methods_supported": []string{"header"},
		"resource_name": "Subdux MCP",
	})
}

func (h *MCPOAuthHandler) ServerMetadata(c echo.Context) error {
	oauthHeaders(c)
	issuer, err := h.Service.WithContext(c.Request().Context()).Issuer()
	if err != nil {
		return oauthError(c, err)
	}
	return c.JSON(http.StatusOK, echo.Map{
		"issuer": issuer, "authorization_endpoint": issuer + "/oauth/authorize", "token_endpoint": issuer + "/oauth/token",
		"registration_endpoint": issuer + "/oauth/register", "revocation_endpoint": issuer + "/oauth/revoke",
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		"revocation_endpoint_auth_methods_supported": []string{"none"}, "response_modes_supported": []string{"query"},
		"scopes_supported":                      []string{"read", "write", "offline_access"},
		"client_id_metadata_document_supported": true, "authorization_response_iss_parameter_supported": true,
	})
}

func (h *MCPOAuthHandler) Register(c echo.Context) error {
	oauthHeaders(c)
	mediaType, _, err := mime.ParseMediaType(c.Request().Header.Get(echo.HeaderContentType))
	if err != nil || mediaType != echo.MIMEApplicationJSON {
		return oauthError(c, &mcpoauth.ProtocolError{Code: "invalid_client_metadata", Description: "content type must be application/json"})
	}
	var metadata mcpoauth.ClientMetadata
	decoder := json.NewDecoder(c.Request().Body)
	if err := decoder.Decode(&metadata); err != nil {
		return oauthError(c, &mcpoauth.ProtocolError{Code: "invalid_client_metadata", Description: "invalid client metadata JSON"})
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		return oauthError(c, &mcpoauth.ProtocolError{Code: "invalid_client_metadata", Description: "invalid client metadata JSON"})
	}
	result, err := h.Service.WithContext(c.Request().Context()).Register(metadata)
	if err != nil {
		return oauthError(c, err)
	}
	return c.JSON(http.StatusCreated, result)
}

func (h *MCPOAuthHandler) Authorize(c echo.Context) error {
	oauthHeaders(c)
	params := c.QueryParams()
	if err := uniqueOAuthParams(params); err != nil {
		return oauthError(c, err)
	}
	handle, err := h.Service.WithContext(c.Request().Context()).Begin(params)
	if err != nil {
		return oauthError(c, err)
	}
	return c.Redirect(http.StatusFound, "/connect/mcp?request="+url.QueryEscape(handle))
}

func (h *MCPOAuthHandler) Token(c echo.Context) error {
	oauthHeaders(c)
	params, err := oauthForm(c)
	if err != nil {
		return oauthError(c, err)
	}
	result, err := h.Service.WithContext(c.Request().Context()).Exchange(params)
	if err != nil {
		return oauthError(c, err)
	}
	return c.JSON(http.StatusOK, result)
}

func (h *MCPOAuthHandler) RevokeToken(c echo.Context) error {
	oauthHeaders(c)
	params, err := oauthForm(c)
	if err != nil {
		return oauthError(c, err)
	}
	if err := h.Service.WithContext(c.Request().Context()).RevokeToken(params.Get("token"), params.Get("client_id")); err != nil {
		return oauthError(c, err)
	}
	return c.NoContent(http.StatusOK)
}

func oauthHumanError(c echo.Context, err error) error {
	var protocol *mcpoauth.ProtocolError
	if !errors.As(err, &protocol) {
		return httpx.WriteError(c, http.StatusInternalServerError, "mcp_oauth_failed")
	}
	return httpx.WriteError(c, http.StatusBadRequest, "mcp_oauth_request_invalid")
}

func (h *MCPOAuthHandler) Consent(c echo.Context) error {
	oauthHeaders(c)
	result, err := h.Service.WithContext(c.Request().Context()).Consent(c.Param("request"), apimw.From(c).UserID)
	if err != nil {
		return oauthHumanError(c, err)
	}
	return c.JSON(http.StatusOK, result)
}

func (h *MCPOAuthHandler) Decide(c echo.Context) error {
	oauthHeaders(c)
	mediaType, _, err := mime.ParseMediaType(c.Request().Header.Get(echo.HeaderContentType))
	if err != nil || mediaType != echo.MIMEApplicationJSON {
		return httpx.WriteError(c, http.StatusUnsupportedMediaType, "mcp_oauth_request_invalid")
	}
	var input struct {
		Approve    *bool `json:"approve"`
		AllowWrite bool  `json:"allow_write"`
	}
	decoder := json.NewDecoder(c.Request().Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Approve == nil {
		return httpx.WriteError(c, http.StatusBadRequest, "mcp_oauth_request_invalid")
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		return httpx.WriteError(c, http.StatusBadRequest, "mcp_oauth_request_invalid")
	}
	userID := apimw.From(c).UserID
	// Approval mints a refreshable 30-day machine credential, so it carries the
	// same step-up as creating an API key. Denying issues nothing and stays
	// ticket-free so a user can always refuse an unexpected request.
	if *input.Approve {
		if err := h.Reauth.WithContext(c.Request().Context()).Consume(
			userID,
			servicereauth.ReauthOperationAuthorizeMCPClient,
			apimw.ReauthTicketFromRequest(c),
		); err != nil {
			return apimw.WriteReauthError(c, err)
		}
	}
	redirect, err := h.Service.WithContext(c.Request().Context()).Decide(c.Param("request"), userID, *input.Approve, input.AllowWrite)
	if err != nil {
		return oauthHumanError(c, err)
	}
	return c.JSON(http.StatusOK, echo.Map{"redirect_uri": redirect})
}

func (h *MCPOAuthHandler) Grants(c echo.Context) error {
	oauthHeaders(c)
	result, err := h.Service.WithContext(c.Request().Context()).ListGrants(apimw.From(c).UserID)
	if err != nil {
		return oauthHumanError(c, err)
	}
	return c.JSON(http.StatusOK, result)
}

func (h *MCPOAuthHandler) UpdateGrant(c echo.Context) error {
	oauthHeaders(c)
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		return httpx.WriteError(c, http.StatusBadRequest, "mcp_oauth_request_invalid")
	}
	mediaType, _, err := mime.ParseMediaType(c.Request().Header.Get(echo.HeaderContentType))
	if err != nil || mediaType != echo.MIMEApplicationJSON {
		return httpx.WriteError(c, http.StatusUnsupportedMediaType, "mcp_oauth_request_invalid")
	}
	var input struct {
		AllowWrite *bool `json:"allow_write"`
	}
	decoder := json.NewDecoder(c.Request().Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.AllowWrite == nil {
		return httpx.WriteError(c, http.StatusBadRequest, "mcp_oauth_request_invalid")
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		return httpx.WriteError(c, http.StatusBadRequest, "mcp_oauth_request_invalid")
	}
	userID := apimw.From(c).UserID
	svc := h.Service.WithContext(c.Request().Context())
	existing, err := svc.GetGrant(userID, uint(id))
	if err != nil {
		return oauthHumanError(c, err)
	}
	// A repeated write permission request is already satisfied. Return the
	// observed grant without a mutation, so a concurrent downgrade cannot be
	// overwritten using this stale read and retries need no new reauth ticket.
	if *input.AllowWrite && slices.Contains(strings.Fields(existing.Scopes), "write") {
		return c.JSON(http.StatusOK, existing)
	}
	// Only an actual escalation needs step-up. Downgrading stays ticket-free.
	if *input.AllowWrite {
		if err := h.Reauth.WithContext(c.Request().Context()).Consume(
			userID,
			servicereauth.ReauthOperationUpdateMCPGrant,
			apimw.ReauthTicketFromRequest(c),
		); err != nil {
			return apimw.WriteReauthError(c, err)
		}
	}
	updated, err := svc.UpdateGrantScope(userID, uint(id), *input.AllowWrite)
	if err != nil {
		return oauthHumanError(c, err)
	}
	return c.JSON(http.StatusOK, updated)
}

func (h *MCPOAuthHandler) RevokeGrant(c echo.Context) error {
	oauthHeaders(c)
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		return httpx.WriteError(c, http.StatusBadRequest, "mcp_oauth_request_invalid")
	}
	if err := h.Service.WithContext(c.Request().Context()).RevokeGrant(apimw.From(c).UserID, uint(id)); err != nil {
		return oauthHumanError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}
