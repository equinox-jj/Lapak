package auth

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/ratelimit"
)

// networkLimit is for all operations together, so that one network cannot try many
// accounts.
var networkLimit = ratelimit.Rule{Name: "auth-network", Max: 30, Window: time.Minute}

type Handler struct {
	service *Service
	limiter *ratelimit.Limiter
	cfg     config.Config
}

func NewHandler(service *Service, limiter *ratelimit.Limiter, cfg config.Config) *Handler {
	return &Handler{service: service, limiter: limiter, cfg: cfg}
}

// limit refuses requests over the limits of the network, of the network and email
// together, and of the email. The email is empty for operations that have none. It
// reports whether to continue.
func (h *Handler) limit(c *gin.Context, operation, email string) bool {
	if err := h.allow(c, operation, strings.ToLower(strings.TrimSpace(email))); err != nil {
		httpx.Fail(c, err)
		return false
	}

	return true
}

func (h *Handler) allow(c *gin.Context, operation, email string) error {
	ctx, network := c.Request.Context(), httpx.ClientNetwork(c)

	// The load test signs everyone in from one address.
	if err := h.limiter.Allow(ctx, networkLimit, network); err != nil && !h.cfg.RateLimitsOff {
		return err
	}

	rule := ratelimit.Rule{Name: operation, Max: 5, Window: time.Minute}
	if err := h.limiter.Allow(ctx, rule, network, email); err != nil || email == "" {
		return err
	}

	// Against guessing from many networks. It is more than the rule above lets one
	// network use, or anyone could lock others out.
	account := ratelimit.Rule{Name: operation + "-account", Max: 100, Window: 15 * time.Minute}
	return h.limiter.Allow(ctx, account, email)
}

func (h *Handler) Register(c *gin.Context) {
	var req openapi.RegisterRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	if !h.limit(c, "register", req.Email) {
		return
	}

	user, err := h.service.Register(c.Request.Context(), RegisterInput{
		Email:    req.Email,
		Password: req.Password,
		FullName: req.FullName,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Header("Location", "/v1/me")
	httpx.JSON(c.Writer, http.StatusCreated, openapi.UserResponse{Data: openapi.User{
		Id:            user.ID.String(),
		Email:         user.Email,
		FullName:      user.FullName,
		EmailVerified: user.EmailVerified,
	}})
}

func (h *Handler) VerifyEmail(c *gin.Context) {
	var req openapi.VerifyEmailRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	if err := h.service.VerifyEmail(c.Request.Context(), req.Token); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) Login(c *gin.Context) {
	var req openapi.LoginRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	if !h.limit(c, "login", req.Email) {
		return
	}

	in := LoginInput{Email: req.Email, Password: req.Password}
	if req.DeviceName != nil {
		in.DeviceName = *req.DeviceName
	}

	tokens, err := h.service.Login(c.Request.Context(), in)
	writeTokens(c, tokens, err)
}

func (h *Handler) LoginWithGoogle(c *gin.Context) {
	var req openapi.GoogleLoginRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	account, err := h.service.GoogleAccount(c.Request.Context(), req.IdToken)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	if !h.limit(c, "google", account.Email) {
		return
	}

	var deviceName string
	if req.DeviceName != nil {
		deviceName = *req.DeviceName
	}

	tokens, err := h.service.LoginWithGoogle(c.Request.Context(), account, deviceName)
	writeTokens(c, tokens, err)
}

func (h *Handler) Refresh(c *gin.Context) {
	var req openapi.RefreshRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	tokens, err := h.service.Refresh(c.Request.Context(), req.RefreshToken)
	writeTokens(c, tokens, err)
}

func writeTokens(c *gin.Context, t Tokens, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Header("Cache-Control", "no-store")
	httpx.JSON(c.Writer, http.StatusOK, openapi.TokensResponse{Data: openapi.Tokens{
		AccessToken:  t.Access,
		RefreshToken: t.Refresh,
		ExpiresIn:    int(t.ExpiresIn.Seconds()),
	}})
}

func (h *Handler) Logout(c *gin.Context) {
	if err := h.service.Logout(c.Request.Context(), httpx.CurrentIdentity(c).SessionID); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// Authenticate is middleware that needs a valid access token.
func (h *Handler) Authenticate(c *gin.Context) {
	scheme, token, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		httpx.Fail(c, ErrUnauthorized)
		return
	}

	session, err := h.service.Authenticate(c.Request.Context(), token)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.SetIdentity(c, httpx.Identity{UserID: session.UserID, SessionID: session.ID})
}

func (h *Handler) ForgotPassword(c *gin.Context) {
	var req openapi.ForgotPasswordRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	if !h.limit(c, "forgot-password", req.Email) {
		return
	}

	if err := h.service.RequestPasswordReset(c.Request.Context(), req.Email); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) ResetPassword(c *gin.Context) {
	var req openapi.ResetPasswordRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	if !h.limit(c, "reset-password", "") {
		return
	}

	if err := h.service.ResetPassword(c.Request.Context(), req.Token, req.Password); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) GetMe(c *gin.Context) {
	profile, err := h.service.Profile(c.Request.Context(), httpx.CurrentIdentity(c).UserID)
	writeProfile(c, profile, err)
}

func (h *Handler) UpdateMe(c *gin.Context) {
	var req openapi.UpdateMeRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	profile, err := h.service.UpdateProfile(c.Request.Context(), httpx.CurrentIdentity(c).UserID, ProfileChanges{
		FullName:  req.FullName,
		Phone:     req.Phone,
		AvatarURL: req.AvatarUrl,
	})
	writeProfile(c, profile, err)
}

func writeProfile(c *gin.Context, p Profile, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := openapi.Profile{
		Id:            p.ID.String(),
		Email:         p.Email,
		FullName:      p.FullName,
		EmailVerified: p.EmailVerified,
		Phone:         optional(p.Phone),
		AvatarUrl:     optional(p.AvatarURL),
		Roles:         make([]openapi.UserRole, len(p.Roles)),
	}

	for i, r := range p.Roles {
		data.Roles[i] = openapi.UserRole{Code: r.Code, Name: r.Name, Permissions: r.Permissions}
		if r.StoreID != nil {
			data.Roles[i].StoreId = optional(r.StoreID.String())
		}
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.ProfileResponse{Data: data})
}

func (h *Handler) ListSessions(c *gin.Context) {
	identity := httpx.CurrentIdentity(c)
	devices, err := h.service.Devices(c.Request.Context(), identity.UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.Session, len(devices))
	for i, d := range devices {
		data[i] = openapi.Session{
			Id:         d.SessionID.String(),
			DeviceName: optional(d.Name),
			CreatedAt:  d.CreatedAt.UTC(),
			Current:    d.SessionID == identity.SessionID,
		}
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.SessionsResponse{Data: data})
}

func (h *Handler) RevokeSession(c *gin.Context, id string) {
	sessionID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrSessionNotFound)
		return
	}

	if err := h.service.RevokeDevice(c.Request.Context(), httpx.CurrentIdentity(c).UserID, sessionID); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// optional leaves an empty value out of the response.
func optional(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}
