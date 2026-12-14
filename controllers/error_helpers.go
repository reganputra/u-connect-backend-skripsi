package controllers

import (
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/reganputra/skripsi-backend/repository"
	"github.com/reganputra/skripsi-backend/service"
	"github.com/reganputra/skripsi-backend/utils"
)

// mapServiceErrorStatus resolves typed sentinel / domain errors via errors.Is / errors.As
// without fragile string matching (M-5).
func mapServiceErrorStatus(err error, fallbackStatus int) int {
	if err == nil {
		return fiber.StatusOK
	}
	var idErr *utils.IDParamError
	if errors.As(err, &idErr) {
		return fiber.StatusBadRequest
	}
	var timeErr *utils.TimeParseError
	if errors.As(err, &timeErr) {
		return fiber.StatusBadRequest
	}
	var uploadErr *utils.UploadValidationError
	if errors.As(err, &uploadErr) {
		return fiber.StatusBadRequest
	}
	var lockedErr *service.ResetLockedError
	if errors.As(err, &lockedErr) {
		return fiber.StatusTooManyRequests
	}
	switch {
	case errors.Is(err, service.ErrForbidden):
		return fiber.StatusForbidden
	case errors.Is(err, service.ErrNotFound), errors.Is(err, repository.ErrNotFound):
		return fiber.StatusNotFound
	case errors.Is(err, service.ErrConflict),
		errors.Is(err, repository.ErrAlreadyRegistered),
		errors.Is(err, repository.ErrAlreadyFollowing),
		errors.Is(err, repository.ErrAlreadyGroupMember):
		return fiber.StatusConflict
	case errors.Is(err, service.ErrBadRequest):
		return fiber.StatusBadRequest
	}
	var fiberErr *fiber.Error
	if errors.As(err, &fiberErr) {
		return fiberErr.Code
	}
	if fallbackStatus <= 0 {
		return fiber.StatusInternalServerError
	}
	return fallbackStatus
}

// respondServiceError maps typed sentinel errors to HTTP status codes and writes
// the canonical JSON error envelope.
func respondServiceError(c *fiber.Ctx, err error, fallbackStatus int) error {
	var lockedErr *service.ResetLockedError
	if errors.As(err, &lockedErr) {
		retrySeconds := int(math.Ceil(lockedErr.RetryAfter.Seconds()))
		if retrySeconds < 1 {
			retrySeconds = 1
		}
		c.Set("Retry-After", strconv.Itoa(retrySeconds))
		c.Set("X-Retry-After", time.Now().Add(time.Duration(retrySeconds)*time.Second).Format(time.RFC3339))
	}
	return utils.ErrorResponse(c, mapServiceErrorStatus(err, fallbackStatus), err.Error())
}

// CentralErrorHandler is the Fiber ErrorHandler mapping any returned sentinel or
// Fiber error into the standard JSON error envelope (M-5).
func CentralErrorHandler(c *fiber.Ctx, err error) error {
	return respondServiceError(c, err, fiber.StatusInternalServerError)
}
