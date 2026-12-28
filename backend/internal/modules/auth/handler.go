package auth

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) Register(c *gin.Context) {
	var req openapi.RegisterRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}
	user, err := h.service.Register(c.Request.Context(), RegisterInput{
		Email: req.Email, Password: req.Password, FullName: req.FullName,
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
	in := LoginInput{Email: req.Email, Password: req.Password}
	if req.DeviceName != nil {
		in.DeviceName = *req.DeviceName
	}
	tokens, err := h.service.Login(c.Request.Context(), in)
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
	if err := h.service.ResetPassword(c.Request.Context(), req.Token, req.Password); err != nil {
		httpx.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
