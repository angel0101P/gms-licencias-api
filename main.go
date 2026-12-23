package main

import (
	"log"
	"os"

	"esphytechs-api/controllers"
	"esphytechs-api/database"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/joho/godotenv"
)

func main() {
	// 1. Cargar variables de entorno desde el archivo .env
	if err := godotenv.Load(); err != nil {
		log.Println("ℹ️  Aviso: Archivo .env no encontrado o no pudo ser leído; se usarán variables del entorno del sistema.")
	}

	// 2. Inicializar conexión a la base de datos PostgreSQL en Neon
	database.ConnectDB()
	defer database.CloseDB()

	// 3. Configurar aplicación Fiber
	app := fiber.New(fiber.Config{
		AppName: "GMS Licencias API v1",
	})

	// Middlewares esenciales
	app.Use(logger.New())  // Registro de peticiones HTTP en consola
	app.Use(recover.New()) // Recuperación ante panics
	app.Use(cors.New())    // Permite llamadas desde clientes de escritorio (Wails) y navegadores

	// Ruta de comprobación de salud (Health Check)
	app.Get("/health", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status":  "online",
			"service": "gms-licencias-api",
		})
	})

	// 4. Montar grupo de rutas /api/v1
	v1 := app.Group("/api/v1")
	v1.Post("/login", controllers.Login)
	v1.Post("/register", controllers.Register)
	v1.Get("/licencia/:usuario_id", controllers.GetLicencia)

	// 5. Iniciar el servidor HTTP
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("🚀 Servidor GMS Licencias API escuchando en el puerto :%s\n", port)
	if err := app.Listen(":" + port); err != nil {
		log.Fatalf("❌ Error al iniciar el servidor Fiber: %v", err)
	}
}
