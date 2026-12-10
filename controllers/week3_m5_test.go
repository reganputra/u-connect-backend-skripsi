package controllers

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/reganputra/skripsi-backend/service"
	"github.com/reganputra/skripsi-backend/utils"
)

func TestSentinelErrorMappingIndependentOfWording(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: CentralErrorHandler})

	app.Get("/items/:id", func(c *fiber.Ctx) error {
		_, ok := utils.MustParseIDParam(c, "id", "item")
		if !ok {
			return nil
		}
		return c.SendStatus(fiber.StatusOK)
	})
	app.Get("/forbidden", func(c *fiber.Ctx) error {
		// Custom message text — must still return 403 via errors.Is(err, service.ErrForbidden)
		return service.ForbiddenError("custom i18n forbidden message")
	})
	app.Get("/missing", func(c *fiber.Ctx) error {
		return service.NotFoundError("resource vanished")
	})
	app.Get("/conflict", func(c *fiber.Ctx) error {
		return service.ConflictError("already exists")
	})

	cases := []struct {
		path string
		want int
	}{
		{"/items/not-a-uint", fiber.StatusBadRequest},
		{"/items/0", fiber.StatusBadRequest},
		{"/items/42", fiber.StatusOK},
		{"/forbidden", fiber.StatusForbidden},
		{"/missing", fiber.StatusNotFound},
		{"/conflict", fiber.StatusConflict},
	}

	for _, tc := range cases {
		res, err := app.Test(httptest.NewRequest("GET", tc.path, nil))
		if err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want {
			t.Fatalf("%s: status=%d want %d", tc.path, res.StatusCode, tc.want)
		}
	}
}
