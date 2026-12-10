package controllers

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/service"
	"github.com/reganputra/skripsi-backend/utils"
)

type EventController struct {
	eventSvc service.EventService
}

func NewEventController(eventSvc service.EventService) *EventController {
	return &EventController{eventSvc: eventSvc}
}

// ─── Event CRUD ───────────────────────────────────────────────────────────────

func (ctrl *EventController) CreateEvent(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}

	title := c.FormValue("title")
	if title == "" {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, "judul wajib diisi")
	}

	photoURL, err := uploadFileIfPresent(c, "photo", "alumni-platform/events")
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, err.Error())
	}

	capacity := parseOptionalInt(c.FormValue("capacity"))

	req := service.EventRequest{
		Title:       title,
		Organizer:   parseOptionalString(c.FormValue("organizer")),
		Description: parseOptionalString(c.FormValue("description")),
		PhotoURL:    parseOptionalString(photoURL),
		Location:    parseOptionalString(c.FormValue("location")),
		Capacity:    capacity,
		StartTime:   parseEventTime(c.FormValue("start_time")),
		Status:      c.FormValue("status"),
	}

	event, err := ctrl.eventSvc.CreateEvent(userID, req)
	if err != nil {
		cleanupUploadedAssets(photoURL)
		return utils.ErrorResponse(c, fiber.StatusBadRequest, err.Error())
	}
	return utils.SuccessResponse(c, fiber.StatusCreated, event)
}

func (ctrl *EventController) GetEvents(c *fiber.Ctx) error {
	page, limit := utils.ParsePagination(c, constant.DefaultLimit)

	events, total, err := ctrl.eventSvc.GetEvents(page, limit)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, "gagal mengambil data acara")
	}
	return utils.PaginatedResponse(c, fiber.StatusOK, events, total, page, limit)
}

func (ctrl *EventController) GetMyOwnedEvents(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	page, limit := utils.ParsePagination(c, constant.DefaultLimit)

	events, total, err := ctrl.eventSvc.GetMyOwnedEvents(userID, page, limit)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, "gagal mengambil data acara milik pengguna")
	}

	return utils.PaginatedResponse(c, fiber.StatusOK, events, total, page, limit)
}

func (ctrl *EventController) GetMyRegisteredEvents(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	page, limit := utils.ParsePagination(c, constant.DefaultLimit)

	events, total, err := ctrl.eventSvc.GetMyRegisteredEvents(userID, page, limit)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, "gagal mengambil data acara terdaftar pengguna")
	}

	return utils.PaginatedResponse(c, fiber.StatusOK, events, total, page, limit)
}

func (ctrl *EventController) GetEventByID(c *fiber.Ctx) error {
	eventID, ok := utils.MustParseIDParam(c, "id", "acara")
	if !ok {
		return nil
	}
	event, err := ctrl.eventSvc.GetEventByID(eventID)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusNotFound, err.Error())
	}
	return utils.SuccessResponse(c, fiber.StatusOK, event)
}

func (ctrl *EventController) UpdateEvent(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	eventID, ok := utils.MustParseIDParam(c, "id", "acara")
	if !ok {
		return nil
	}

	photoURL, err := uploadFileIfPresent(c, "photo", "alumni-platform/events")
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, err.Error())
	}

	req := service.EventRequest{
		Title:       c.FormValue("title"),
		Organizer:   parseOptionalString(c.FormValue("organizer")),
		Description: parseOptionalString(c.FormValue("description")),
		PhotoURL:    parseOptionalString(photoURL),
		Location:    parseOptionalString(c.FormValue("location")),
		Capacity:    parseOptionalInt(c.FormValue("capacity")),
		StartTime:   parseEventTime(c.FormValue("start_time")),
		Status:      c.FormValue("status"),
	}

	event, err := ctrl.eventSvc.UpdateEvent(userID, eventID, req)
	if err != nil {
		cleanupUploadedAssets(photoURL)
		return respondServiceError(c, err, fiber.StatusBadRequest)
	}
	return utils.SuccessResponse(c, fiber.StatusOK, event)
}

func (ctrl *EventController) DeleteEvent(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	eventID, ok := utils.MustParseIDParam(c, "id", "acara")
	if !ok {
		return nil
	}
	if err := ctrl.eventSvc.DeleteEvent(userID, eventID); err != nil {
		return respondServiceError(c, err, fiber.StatusNotFound)
	}
	return utils.SuccessResponse(c, fiber.StatusOK, fiber.Map{"message": "acara berhasil dihapus"})
}

// ─── Registration ─────────────────────────────────────────────────────────────

func (ctrl *EventController) RegisterForEvent(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	eventID, ok := utils.MustParseIDParam(c, "id", "acara")
	if !ok {
		return nil
	}
	if err := ctrl.eventSvc.RegisterForEvent(userID, eventID); err != nil {
		if mapServiceErrorStatus(err, 0) == fiber.StatusConflict {
			return utils.ErrorResponse(c, fiber.StatusConflict, "sudah terdaftar untuk acara ini")
		}
		return respondServiceError(c, err, fiber.StatusBadRequest)
	}
	return utils.SuccessResponse(c, fiber.StatusOK, fiber.Map{"message": "berhasil mendaftar"})
}

func (ctrl *EventController) CancelRegistration(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	eventID, ok := utils.MustParseIDParam(c, "id", "acara")
	if !ok {
		return nil
	}
	if err := ctrl.eventSvc.CancelRegistration(userID, eventID); err != nil {
		return respondServiceError(c, err, fiber.StatusBadRequest)
	}
	return utils.SuccessResponse(c, fiber.StatusOK, fiber.Map{"message": "pendaftaran berhasil dibatalkan"})
}

func (ctrl *EventController) GetParticipants(c *fiber.Ctx) error {
	eventID, ok := utils.MustParseIDParam(c, "id", "acara")
	if !ok {
		return nil
	}
	participants, err := ctrl.eventSvc.GetParticipants(eventID)
	if err != nil {
		return respondServiceError(c, err, fiber.StatusNotFound)
	}
	return utils.SuccessResponse(c, fiber.StatusOK, participants)
}

// ─── Agenda ───────────────────────────────────────────────────────────────────

func (ctrl *EventController) AddAgenda(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	eventID, ok := utils.MustParseIDParam(c, "id", "acara")
	if !ok {
		return nil
	}

	req := service.EventAgendaRequest{}
	if err := c.BodyParser(&req); err != nil {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, "isi permintaan tidak valid")
	}

	agenda, err := ctrl.eventSvc.AddAgenda(userID, eventID, req)
	if err != nil {
		return respondServiceError(c, err, fiber.StatusBadRequest)
	}
	return utils.SuccessResponse(c, fiber.StatusCreated, agenda)
}

func (ctrl *EventController) UpdateAgenda(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	agendaID, ok := utils.MustParseIDParam(c, "id", "agenda")
	if !ok {
		return nil
	}

	req := service.EventAgendaRequest{}
	if err := c.BodyParser(&req); err != nil {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, "isi permintaan tidak valid")
	}

	agenda, err := ctrl.eventSvc.UpdateAgenda(userID, agendaID, req)
	if err != nil {
		return respondServiceError(c, err, fiber.StatusBadRequest)
	}
	return utils.SuccessResponse(c, fiber.StatusOK, agenda)
}

func (ctrl *EventController) DeleteAgenda(c *fiber.Ctx) error {
	userID, err := getUserIDFromToken(c)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, err.Error())
	}
	agendaID, ok := utils.MustParseIDParam(c, "id", "agenda")
	if !ok {
		return nil
	}
	if err := ctrl.eventSvc.DeleteAgenda(userID, agendaID); err != nil {
		return respondServiceError(c, err, fiber.StatusNotFound)
	}
	return utils.SuccessResponse(c, fiber.StatusOK, fiber.Map{"message": "item agenda berhasil dihapus"})
}

// parseEventTime mem-parsing string waktu RFC3339 ke dalam *time.Time.
func parseEventTime(val string) *time.Time {
	if val == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, val)
	if err != nil {
		return nil
	}
	return &t
}
