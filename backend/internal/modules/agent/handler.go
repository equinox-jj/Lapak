package agent

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

const defaultDays = 30

type Handler struct {
	service *Service
	mcp     http.Handler
}

func NewHandler(service *Service, api API) *Handler {
	return &Handler{service: service, mcp: newMCP(api)}
}

// HasToken reports whether the request carries an agent token, valid or not.
func HasToken(c *gin.Context) bool { return bearerSecret(c) != "" }

// AuthenticateAgent is middleware that needs a valid agent token with this scope.
// An empty scope is for what no agent may do.
func (h *Handler) AuthenticateAgent(c *gin.Context, scope string) {
	access, ok := h.authenticate(c)
	switch {
	case !ok:
	case scope == "":
		httpx.Fail(c, ErrForbidden)
	case !slices.Contains(access.Scopes, scope):
		httpx.Fail(c, missingScope(scope))
	default:
		httpx.SetIdentity(c, httpx.Identity{UserID: access.UserID})
	}
}

// ServeMCP answers assistants that speak the Model Context Protocol.
func (h *Handler) ServeMCP(c *gin.Context) {
	if !HasToken(c) {
		httpx.Fail(c, ErrTokenRequired)
		return
	}

	access, ok := h.authenticate(c)
	if !ok {
		return
	}

	h.mcp.ServeHTTP(c.Writer, withCaller(c.Request, caller{
		scopes:        access.Scopes,
		authorization: c.GetHeader("Authorization"),
		remoteAddr:    c.Request.RemoteAddr,
		traceID:       httpx.TraceID(c),
	}))
}

// authenticate writes the problem itself when it reports false.
func (h *Handler) authenticate(c *gin.Context) (Access, bool) {
	access, err := h.service.Authenticate(c.Request.Context(), bearerSecret(c))
	if err != nil {
		httpx.Fail(c, err)
		return Access{}, false
	}

	return access, true
}

func bearerSecret(c *gin.Context) string {
	scheme, secret, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(secret, secretPrefix) {
		return ""
	}

	return secret
}

func (h *Handler) ListAgentTokens(c *gin.Context) {
	tokens, err := h.service.Tokens(c.Request.Context(), httpx.CurrentIdentity(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.AgentToken, len(tokens))
	for i, t := range tokens {
		data[i] = tokenBody(t)
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.AgentTokensResponse{Data: data})
}

func (h *Handler) CreateAgentToken(c *gin.Context) {
	var req openapi.CreateAgentTokenRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	in := Input{Name: req.Name, Days: defaultDays}
	for _, scope := range req.Scopes {
		in.Scopes = append(in.Scopes, string(scope))
	}

	if req.ExpiresInDays != nil {
		in.Days = *req.ExpiresInDays
	}

	token, secret, err := h.service.Create(c.Request.Context(), httpx.CurrentIdentity(c).UserID, in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// There is no route for one token, so there is no Location.
	c.Header("Cache-Control", "no-store")
	httpx.JSON(c.Writer, http.StatusCreated, openapi.NewAgentTokenResponse{
		Data: openapi.NewAgentToken{Token: tokenBody(token), Secret: secret},
	})
}

func (h *Handler) RevokeAgentToken(c *gin.Context, id string) {
	tokenID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrTokenNotFound)
		return
	}

	if err := h.service.Revoke(c.Request.Context(), httpx.CurrentIdentity(c).UserID, tokenID); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func tokenBody(t Token) openapi.AgentToken {
	body := openapi.AgentToken{
		Id:        t.ID.String(),
		Name:      t.Name,
		Scopes:    make([]openapi.AgentScope, len(t.Scopes)),
		ExpiresAt: t.ExpiresAt.UTC(),
		CreatedAt: t.CreatedAt.UTC(),
	}

	for i, scope := range t.Scopes {
		body.Scopes[i] = openapi.AgentScope(scope)
	}

	return body
}
