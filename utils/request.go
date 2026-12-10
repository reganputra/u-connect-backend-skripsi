package utils

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/dto"
)

// PaginationParams is the canonical pagination parameter pair used across list endpoints (M-5).
type PaginationParams struct {
	Page  int
	Limit int
}

// ParsePaginationParams reads page/limit query params using constant.DefaultPage,
// caller defaultLimit (falling back to constant.DefaultLimit), and constant.MaxLimit.
func ParsePaginationParams(c *fiber.Ctx, defaultLimit int) PaginationParams {
	if defaultLimit <= 0 || defaultLimit > constant.MaxLimit {
		defaultLimit = constant.DefaultLimit
	}
	page, _ := strconv.Atoi(c.Query("page", strconv.Itoa(constant.DefaultPage)))
	if page < constant.DefaultPage {
		page = constant.DefaultPage
	}
	limit, _ := strconv.Atoi(c.Query("limit", strconv.Itoa(defaultLimit)))
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > constant.MaxLimit {
		limit = constant.MaxLimit
	}
	return PaginationParams{Page: page, Limit: limit}
}

// ParsePagination reads page/limit query params with caller-supplied defaults
// and clamps them to [1, constant.MaxLimit].
func ParsePagination(c *fiber.Ctx, defaultLimit int) (page, limit int) {
	p := ParsePaginationParams(c, defaultLimit)
	return p.Page, p.Limit
}

// NormalizePagination clamps service-level page/limit arguments to canonical bounds.
func NormalizePagination(page, limit int) (int, int) {
	if page < constant.DefaultPage {
		page = constant.DefaultPage
	}
	if limit <= 0 {
		limit = constant.DefaultLimit
	}
	if limit > constant.MaxLimit {
		limit = constant.MaxLimit
	}
	return page, limit
}

// ParseIDParam parses a uint path/query param and returns an *IDParamError when
// it is missing, zero, or malformed.
func ParseIDParam(c *fiber.Ctx, param, label string) (uint, error) {
	raw := c.Params(param)
	if raw == "" {
		raw = c.Query(param, "")
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		return 0, &IDParamError{Label: label, Raw: raw}
	}
	return uint(id), nil
}

// IDParamError is returned by ParseIDParam; callers may render it directly.
type IDParamError struct {
	Label string
	Raw   string
}

func (e *IDParamError) Error() string {
	if e.Label != "" {
		return "ID " + e.Label + " tidak valid"
	}
	return dto.MsgInvalidUserID
}

// MustParseIDParam parses an ID param and writes the standardized 400 response
// itself, returning (id, false) when the error response was already sent.
func MustParseIDParam(c *fiber.Ctx, param, label string) (uint, bool) {
	id, err := ParseIDParam(c, param, label)
	if err != nil {
		_ = ErrorResponse(c, fiber.StatusBadRequest, err.Error())
		return 0, false
	}
	return id, true
}

// ParseRFC3339 parses an RFC3339 timestamp, returning a *TimeParseError when
// empty or malformed.
func ParseRFC3339(value string) (*time.Time, error) {
	if value == "" {
		return nil, &TimeParseError{Value: value}
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, &TimeParseError{Value: value}
	}
	return &t, nil
}

// TimeParseError is returned by ParseRFC3339.
type TimeParseError struct {
	Value string
}

func (e *TimeParseError) Error() string {
	return dto.MsgInvalidSessionDate
}

// ClampInt constrains v to [min, max], returning def when v is below min.
func ClampInt(v, min, max, def int) int {
	if v < min {
		return def
	}
	if v > max {
		return max
	}
	return v
}

// ParseEvaluationParams reads the shared top_n / student_ids query params used by
// the evaluation endpoints. topN is clamped to (0, max]; studentIDs is optional.
func ParseEvaluationParams(c *fiber.Ctx, max int) (topN int, studentIDs []uint) {
	topN, _ = strconv.Atoi(c.Query("top_n", strconv.Itoa(constant.TopNDefault)))
	if topN <= 0 || topN > max {
		topN = constant.TopNDefault
	}
	if raw := c.Query("student_ids"); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if id, err := strconv.ParseUint(part, 10, 64); err == nil && id > 0 {
				studentIDs = append(studentIDs, uint(id))
			}
		}
	}
	return topN, studentIDs
}
