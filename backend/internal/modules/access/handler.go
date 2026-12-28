package access

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

// Authorize is middleware that needs a permission, after authentication. On
// routes with a storeId the user must have it for that store.
func (h *Handler) Authorize(c *gin.Context, permission string) {
	var storeID *uuid.UUID
	if param, ok := c.Params.Get("storeId"); ok {
		id, err := uuid.Parse(param)
		if err != nil {
			httpx.Fail(c, ErrStoreNotFound)
			return
		}

		storeID = &id
	}

	userID := httpx.CurrentIdentity(c).UserID
	if err := h.service.Authorize(c.Request.Context(), userID, permission, storeID); err != nil {
		httpx.Fail(c, err)
	}
}

func (h *Handler) ListPermissions(c *gin.Context) {
	permissions, err := h.service.Permissions(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.Permission, len(permissions))
	for i, p := range permissions {
		data[i].Code = p.Code
		if p.Description != "" {
			data[i].Description = &p.Description
		}
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.PermissionsResponse{Data: data})
}

func (h *Handler) ListRoles(c *gin.Context) {
	roles, err := h.service.Roles(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.Role, len(roles))
	for i, r := range roles {
		data[i] = roleBody(r)
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.RolesResponse{Data: data})
}

func (h *Handler) CreateRole(c *gin.Context) {
	var req openapi.CreateRoleRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	role, err := h.service.CreateRole(c.Request.Context(), httpx.CurrentIdentity(c).UserID, RoleInput{
		Code:        req.Code,
		Name:        req.Name,
		Scope:       string(req.Scope),
		Permissions: req.Permissions,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Header("Location", "/v1/admin/roles/"+role.ID.String())
	httpx.JSON(c.Writer, http.StatusCreated, openapi.RoleResponse{Data: roleBody(role)})
}

func (h *Handler) UpdateRole(c *gin.Context, id string) {
	roleID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrRoleNotFound)
		return
	}

	var req openapi.UpdateRoleRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	role, err := h.service.UpdateRole(c.Request.Context(), httpx.CurrentIdentity(c).UserID, roleID, RoleInput{
		Name:        req.Name,
		Permissions: req.Permissions,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.RoleResponse{Data: roleBody(role)})
}

func (h *Handler) DeleteRole(c *gin.Context, id string) {
	roleID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrRoleNotFound)
		return
	}

	if err := h.service.DeleteRole(c.Request.Context(), httpx.CurrentIdentity(c).UserID, roleID); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func roleBody(r Role) openapi.Role {
	return openapi.Role{
		Id:          r.ID.String(),
		Code:        r.Code,
		Name:        r.Name,
		Scope:       openapi.RoleScope(r.Scope),
		IsSystem:    r.IsSystem,
		Permissions: r.Permissions,
	}
}
