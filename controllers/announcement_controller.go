package controllers

import (
	"github.com/gofiber/fiber/v2"
	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/service"
	"github.com/reganputra/skripsi-backend/utils"
)

type AnnouncementController struct {
	svc service.AnnouncementService
}

func NewAnnouncementController(svc service.AnnouncementService) *AnnouncementController {
	return &AnnouncementController{svc: svc}
}

func (ctrl *AnnouncementController) CreateBroadcast(c *fiber.Ctx) error {
	adminID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, "tidak terautentikasi")
	}

	var req service.CreateAnnouncementRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, "body permintaan tidak valid")
	}

	a, err := ctrl.svc.CreateBroadcast(adminID, req, c.IP(), c.Get("User-Agent"))
	if err != nil {
		return respondServiceError(c, err, fiber.StatusInternalServerError)
	}

	return utils.SuccessResponse(c, fiber.StatusCreated, a)
}

func (ctrl *AnnouncementController) UpdateAnnouncement(c *fiber.Ctx) error {
	adminID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, "tidak terautentikasi")
	}

	id, ok := utils.MustParseIDParam(c, "id", "pengumuman")
	if !ok {
		return nil
	}

	var req service.UpdateAnnouncementRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, "body permintaan tidak valid")
	}

	a, err := ctrl.svc.UpdateAnnouncement(adminID, id, req, c.IP(), c.Get("User-Agent"))
	if err != nil {
		return respondServiceError(c, err, fiber.StatusInternalServerError)
	}

	return utils.SuccessResponse(c, fiber.StatusOK, a)
}

func (ctrl *AnnouncementController) GetAnnouncements(c *fiber.Ctx) error {
	page, limit := utils.ParsePagination(c, constant.DefaultLimit)
	items, total, err := ctrl.svc.GetAnnouncements(page, limit)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, err.Error())
	}
	return utils.PaginatedResponse(c, fiber.StatusOK, items, total, page, limit)
}

func (ctrl *AnnouncementController) DeleteAnnouncement(c *fiber.Ctx) error {
	adminID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, "tidak terautentikasi")
	}

	id, ok := utils.MustParseIDParam(c, "id", "pengumuman")
	if !ok {
		return nil
	}

	if err := ctrl.svc.DeleteAnnouncement(adminID, id, c.IP(), c.Get("User-Agent")); err != nil {
		return respondServiceError(c, err, fiber.StatusInternalServerError)
	}

	return utils.SuccessResponse(c, fiber.StatusOK, fiber.Map{"message": "pengumuman berhasil dihapus"})
}

func (ctrl *AnnouncementController) GetActiveBanners(c *fiber.Ctx) error {
	role, _ := getUserRoleFromToken(c)
	items, err := ctrl.svc.GetActiveBanners(role)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, err.Error())
	}
	return utils.SuccessResponse(c, fiber.StatusOK, items)
}
