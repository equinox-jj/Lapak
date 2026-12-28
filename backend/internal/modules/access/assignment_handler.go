package access

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

func (h *Handler) ListUserRoles(c *gin.Context, id string) {
	userID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrUserNotFound)
		return
	}

	assignments, err := h.service.Assignments(c.Request.Context(), userID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := make([]openapi.RoleAssignment, len(assignments))
	for i, a := range assignments {
		data[i] = assignmentBody(a)
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.RoleAssignmentsResponse{Data: data})
}

func (h *Handler) AssignRole(c *gin.Context, id string) {
	userID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrUserNotFound)
		return
	}

	var req openapi.AssignRoleRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	in := Assignment{UserID: userID}
	if in.RoleID, err = uuid.Parse(req.RoleId); err != nil {
		httpx.Fail(c, ErrRoleNotFound)
		return
	}

	if req.StoreId != nil {
		storeID, err := uuid.Parse(*req.StoreId)
		if err != nil {
			httpx.Fail(c, ErrStoreNotFound)
			return
		}

		in.StoreID = &storeID
	}

	a, err := h.service.AssignRole(c.Request.Context(), httpx.CurrentIdentity(c).UserID, in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	data := assignmentBody(a)
	c.Header("Location", "/v1/admin/users/"+data.UserId+"/roles/"+data.Id)
	httpx.JSON(c.Writer, http.StatusCreated, openapi.RoleAssignmentResponse{Data: data})
}

func (h *Handler) RemoveRole(c *gin.Context, id, assignmentID string) {
	userID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrUserNotFound)
		return
	}

	assignment, err := uuid.Parse(assignmentID)
	if err != nil {
		httpx.Fail(c, ErrAssignmentNotFound)
		return
	}

	actorID := httpx.CurrentIdentity(c).UserID
	if err := h.service.RemoveRole(c.Request.Context(), actorID, userID, assignment); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func assignmentBody(a Assignment) openapi.RoleAssignment {
	body := openapi.RoleAssignment{
		Id:       a.ID.String(),
		UserId:   a.UserID.String(),
		RoleId:   a.RoleID.String(),
		RoleCode: a.RoleCode,
		RoleName: a.RoleName,
	}

	if a.StoreID != nil {
		storeID := a.StoreID.String()
		body.StoreId = &storeID
	}

	return body
}
