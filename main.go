package main

import (
	_ "embed"
	"log"
	"os"

	"esphytechs-api/controllers"
	"esphytechs-api/database"
	"esphytechs-api/middleware"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/joho/godotenv"
)

//go:embed admin/index.html
var adminHTML []byte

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

	// Panel de administración web embebido en el binario
	app.Get("/admin", func(c *fiber.Ctx) error {
		c.Type("html", "utf-8")
		return c.Send(adminHTML)
	})

	// 4. Montar grupo de rutas /api/v1
	v1 := app.Group("/api/v1")
	v1.Post("/login", controllers.Login)
	v1.Post("/register", controllers.Register)
	v1.Get("/licencia/:usuario_id", controllers.GetLicencia)
	v1.Post("/pagos", controllers.ReportarPago)
	v1.Get("/pagos/:usuario_id", controllers.GetPagosUsuario)

	// Rutas privadas de administración protegidas por X-Admin-Key
	adminAPI := v1.Group("/admin", middleware.AdminAuth())
	adminAPI.Get("/usuarios", controllers.AdminListUsuarios)
	adminAPI.Post("/usuarios", controllers.AdminCreateUsuario)
	adminAPI.Patch("/licencias/:usuario_id", controllers.AdminUpdateLicencia)
	adminAPI.Get("/pagos", controllers.AdminListPagos)
	adminAPI.Patch("/pagos/:id", controllers.AdminUpdatePago)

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
