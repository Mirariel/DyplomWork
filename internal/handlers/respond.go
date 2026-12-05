package handlers

import "github.com/gofiber/fiber/v2"

// fail — відповідь з помилкою у форматі API: {"error": msg}.
func fail(c *fiber.Ctx, status int, msg string) error {
	return c.Status(status).JSON(fiber.Map{"error": msg})
}
