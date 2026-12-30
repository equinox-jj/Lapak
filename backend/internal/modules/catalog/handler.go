package catalog

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/platform/storage"
)

type Handler struct {
	service *Service
	files   *storage.Storage
}

func NewHandler(service *Service, files *storage.Storage) *Handler {
	return &Handler{service: service, files: files}
}

func (h *Handler) ListCategories(c *gin.Context) {
	categories, err := h.service.Categories(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.CategoryTreeResponse{Data: categoryTree(categories)})
}

func (h *Handler) CreateCategory(c *gin.Context) {
	var req openapi.CreateCategoryRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	var parent Parent
	if req.ParentId != nil {
		var err error
		if parent, err = parseParent(*req.ParentId); err != nil {
			httpx.Fail(c, err)
			return
		}
	}

	actorID := httpx.CurrentIdentity(c).UserID
	category, err := h.service.CreateCategory(c.Request.Context(), actorID, req.Name, parent.ID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// There is no route for one category, so there is no Location.
	httpx.JSON(c.Writer, http.StatusCreated, openapi.CategoryResponse{Data: categoryBody(category)})
}

func (h *Handler) UpdateCategory(c *gin.Context, id string) {
	categoryID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrCategoryNotFound)
		return
	}

	var req openapi.UpdateCategoryRequest
	if err := httpx.Decode(c, &req); err != nil {
		httpx.Fail(c, err)
		return
	}

	changes := CategoryChanges{Name: req.Name}
	if req.ParentId != nil {
		parent, err := parseParent(*req.ParentId)
		if err != nil {
			httpx.Fail(c, err)
			return
		}

		changes.Parent = &parent
	}

	actorID := httpx.CurrentIdentity(c).UserID
	category, err := h.service.UpdateCategory(c.Request.Context(), actorID, categoryID, changes)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	httpx.JSON(c.Writer, http.StatusOK, openapi.CategoryResponse{Data: categoryBody(category)})
}

func (h *Handler) DeleteCategory(c *gin.Context, id string) {
	categoryID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrCategoryNotFound)
		return
	}

	if err := h.service.DeleteCategory(c.Request.Context(), httpx.CurrentIdentity(c).UserID, categoryID); err != nil {
		httpx.Fail(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// parseParent reads a parentId, where empty means the top level.
func parseParent(s string) (Parent, error) {
	if s == "" {
		return Parent{}, nil
	}

	id, err := uuid.Parse(s)
	if err != nil {
		return Parent{}, ErrCategoryNotFound
	}

	return Parent{ID: &id}, nil
}

func categoryBody(c Category) openapi.Category {
	body := openapi.Category{Id: c.ID.String(), Name: c.Name, Slug: c.Slug}
	if c.ParentID != nil {
		body.ParentId = new(c.ParentID.String())
	}

	return body
}

// categoryTree keeps the order of the categories at every level.
func categoryTree(categories []Category) []openapi.CategoryNode {
	byParent := map[uuid.UUID][]Category{}
	for _, c := range categories {
		var parentID uuid.UUID // stays zero at the top level
		if c.ParentID != nil {
			parentID = *c.ParentID
		}

		byParent[parentID] = append(byParent[parentID], c)
	}

	return categoryNodes(byParent, uuid.Nil)
}

func categoryNodes(byParent map[uuid.UUID][]Category, parentID uuid.UUID) []openapi.CategoryNode {
	nodes := make([]openapi.CategoryNode, len(byParent[parentID]))
	for i, c := range byParent[parentID] {
		nodes[i] = openapi.CategoryNode{
			Id:       c.ID.String(),
			Name:     c.Name,
			Slug:     c.Slug,
			Children: categoryNodes(byParent, c.ID),
		}
	}

	return nodes
}
