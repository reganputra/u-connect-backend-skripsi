package utils

import "github.com/gofiber/fiber/v2"

// ApiError is the canonical machine-readable error contract (L-3).
type ApiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func SuccessResponse(c *fiber.Ctx, status int, data any) error {
	return c.Status(status).JSON(fiber.Map{
		"success": true,
		"data":    data,
	})
}

func ErrorResponse(c *fiber.Ctx, status int, message string) error {
	return ErrorResponseWithCode(c, status, defaultErrorCode(status), message)
}

func ErrorResponseWithCode(c *fiber.Ctx, status int, code, message string) error {
	if code == "" {
		code = defaultErrorCode(status)
	}
	return c.Status(status).JSON(fiber.Map{
		"success": false,
		"code":    code,
		"error":   message,
	})
}

func defaultErrorCode(status int) string {
	switch status {
	case fiber.StatusBadRequest:
		return "BAD_REQUEST"
	case fiber.StatusUnauthorized:
		return "UNAUTHORIZED"
	case fiber.StatusForbidden:
		return "FORBIDDEN"
	case fiber.StatusNotFound:
		return "NOT_FOUND"
	case fiber.StatusConflict:
		return "CONFLICT"
	case fiber.StatusRequestEntityTooLarge:
		return "PAYLOAD_TOO_LARGE"
	case fiber.StatusTooManyRequests:
		return "TOO_MANY_REQUESTS"
	case fiber.StatusServiceUnavailable:
		return "SERVICE_UNAVAILABLE"
	default:
		return "INTERNAL_ERROR"
	}
}

// PaginatedResponse writes the standard success envelope with a paginated
// "data" key plus total/page/limit metadata.
func PaginatedResponse(c *fiber.Ctx, status int, data any, total int64, page, limit int) error {
	return PaginatedResponseWithExtra(c, status, data, total, page, limit, nil)
}

// PaginatedResponseWithExtra writes the canonical total/page/limit/data
// paginated envelope while merging optional extra/legacy fields (M-5).
func PaginatedResponseWithExtra(c *fiber.Ctx, status int, data any, total int64, page, limit int, extra fiber.Map) error {
	payload := fiber.Map{
		"total": total,
		"page":  page,
		"limit": limit,
		"data":  data,
	}
	for k, v := range extra {
		if k == "total" || k == "page" || k == "limit" || k == "data" {
			continue
		}
		payload[k] = v
	}
	return SuccessResponse(c, status, payload)
}
