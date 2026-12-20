package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/validator"
)

// CredentialGroupHandler — CRUD для груп API ключів.
type CredentialGroupHandler struct {
	groups *models.CredentialGroupRepository
}

func NewCredentialGroupHandler(groups *models.CredentialGroupRepository) *CredentialGroupHandler {
	return &CredentialGroupHandler{groups: groups}
}

type createGroupRequest struct {
	Name      string  `json:"name"       validate:"required,min=1,max=100"`
	MemberIDs []int64 `json:"member_ids"`
}

// POST /api/credential-groups
func (h *CredentialGroupHandler) Create(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)

	var req createGroupRequest
	if err := c.BodyParser(&req); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid body")
	}
	if err := validator.Validate(&req); err != nil {
		return fail(c, fiber.StatusUnprocessableEntity, err.Error())
	}

	g := &models.CredentialGroup{UserID: userID, Name: req.Name}
	if err := h.groups.Create(g, req.MemberIDs); err != nil {
		if errors.Is(err, models.ErrGroupMemberNotFound) {
			return fail(c, fiber.StatusNotFound, err.Error())
		}
		return fail(c, fiber.StatusConflict, "group name already exists")
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"id":         g.ID,
		"name":       g.Name,
		"member_ids": req.MemberIDs,
	})
}

// GET /api/credential-groups
func (h *CredentialGroupHandler) List(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	groups, err := h.groups.ListByUser(userID)
	if err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(groups)
}

// DELETE /api/credential-groups/:id
func (h *CredentialGroupHandler) Delete(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}
	if err := h.groups.Delete(int64(id), userID); err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"status": "ok"})
}

type updateMembersRequest struct {
	MemberIDs []int64 `json:"member_ids" validate:"required"`
}

// PUT /api/credential-groups/:id/members
func (h *CredentialGroupHandler) SetMembers(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}

	var req updateMembersRequest
	if err := c.BodyParser(&req); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid body")
	}

	err = h.groups.SetMembers(int64(id), middleware.GetUserID(c), req.MemberIDs)
	if errors.Is(err, models.ErrGroupNotFound) || errors.Is(err, models.ErrGroupMemberNotFound) {
		return fail(c, fiber.StatusNotFound, err.Error())
	}
	if err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"status": "ok"})
}
