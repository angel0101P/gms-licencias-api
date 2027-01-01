package main

import (
	_ "embed"
	"log"
	"os"
	"time"

	"esphytechs-api/controllers"
	"esphytechs-api/database"
	"esphytechs-api/middleware"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/joho/godotenv"
)

//go:embed admin/index.html
var adminHTML []byte

func rateLimitHandler(c *fiber.Ctx) error {
	return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
		"error": "Demasiadas solicitudes. Intenta de nuevo en un minuto.",
	})
}

func main() {
	// 1. Cargar variables de entorno desde el archivo .env
	if err := godotenv.Load(); err != nil {
		log.Println("ℹ️  Aviso: Archivo .env no encontrado o no pudo ser leído; se usarán variables del entorno del sistema.")
	}

	// Validar que JWT_SECRET esté configurada antes de iniciar el servidor
	middleware.ValidateJWTSecret()

	// 2. Inicializar conexión a la base de datos PostgreSQL en Neon
	database.ConnectDB()
	defer database.CloseDB()

	// 3. Configurar aplicación Fiber con timeouts explícitos
	app := fiber.New(fiber.Config{
		AppName:      "GMS Licencias API v1",
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	})

	// Middlewares esenciales
	app.Use(logger.New())  // Registro de peticiones HTTP en consola
	app.Use(recover.New()) // Recuperación ante panics
	app.Use(cors.New())    // Permite llamadas desde clientes de escritorio (Wails) y navegadores

	// Cabeceras básicas de seguridad HTTP
	app.Use(func(c *fiber.Ctx) error {
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("X-Frame-Options", "DENY")
		return c.Next()
	})

	// Ruta de comprobación de salud (Health Check con verificación real de Neon)
	app.Get("/health", func(c *fiber.Ctx) error {
		if database.DB == nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status":   "degraded",
				"service":  "gms-licencias-api",
				"database": "unreachable",
			})
		}
		if err := database.DB.Ping(); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status":   "degraded",
				"service":  "gms-licencias-api",
				"database": "unreachable",
			})
		}
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status":   "online",
			"service":  "gms-licencias-api",
			"database": "ok",
		})
	})

	// Panel de administración web embebido en el binario
	app.Get("/admin", func(c *fiber.Ctx) error {
		c.Type("html", "utf-8")
		return c.Send(adminHTML)
	})

	// Limitadores de tasa por endpoint sensible
	loginLimiter := limiter.New(limiter.Config{
		Max:          10,
		Expiration:   1 * time.Minute,
		LimitReached: rateLimitHandler,
	})
	registerLimiter := limiter.New(limiter.Config{
		Max:          5,
		Expiration:   1 * time.Minute,
		LimitReached: rateLimitHandler,
	})
	forgotLimiter := limiter.New(limiter.Config{
		Max:          5,
		Expiration:   1 * time.Minute,
		LimitReached: rateLimitHandler,
	})
	resetLimiter := limiter.New(limiter.Config{
		Max:          10,
		Expiration:   1 * time.Minute,
		LimitReached: rateLimitHandler,
	})
	pagosLimiter := limiter.New(limiter.Config{
		Max:          10,
		Expiration:   1 * time.Minute,
		LimitReached: rateLimitHandler,
	})
	adminLimiter := limiter.New(limiter.Config{
		Max:          60,
		Expiration:   1 * time.Minute,
		LimitReached: rateLimitHandler,
	})

	// Rutas públicas de recuperación de contraseña (/api/auth/*)
	authAPI := app.Group("/api/auth")
	authAPI.Post("/forgot-password", forgotLimiter, controllers.ForgotPassword)
	authAPI.Post("/reset-password", resetLimiter, controllers.ResetPassword)

	// 4. Montar grupo de rutas /api/v1
	v1 := app.Group("/api/v1")

	// Endpoints públicos
	v1.Post("/login", loginLimiter, controllers.Login)
	v1.Post("/register", registerLimiter, controllers.Register)
	v1.Post("/forgot-password", forgotLimiter, controllers.ForgotPassword)
	v1.Post("/reset-password", resetLimiter, controllers.ResetPassword)
	v1.Get("/config/pagos", controllers.GetConfigPagos)
	v1.Get("/config/soporte", controllers.GetConfigSoporte)

	// Endpoints de cliente protegidos por JWT (Authorization: Bearer <token>)
	userAuth := middleware.UserAuth()
	v1.Put("/auth/cambiar-correo", resetLimiter, userAuth, controllers.CambiarCorreo)
	v1.Put("/auth/cambiar-password", resetLimiter, userAuth, controllers.CambiarPassword)
	v1.Get("/licencia/:usuario_id", userAuth, controllers.GetLicencia)
	v1.Post("/pagos", pagosLimiter, userAuth, controllers.ReportarPago)
	v1.Get("/pagos/:usuario_id", userAuth, controllers.GetPagosUsuario)
	v1.Get("/notificaciones/:usuario_id", userAuth, controllers.GetNotificaciones)
	v1.Patch("/notificaciones/:id/leer", userAuth, controllers.MarcarNotificacionLeida)

	// Rutas privadas de administración protegidas por rate limit + X-Admin-Key
	adminAPI := v1.Group("/admin", adminLimiter, middleware.AdminAuth())
	adminAPI.Get("/usuarios", controllers.AdminListUsuarios)
	adminAPI.Post("/usuarios", controllers.AdminCreateUsuario)
	adminAPI.Patch("/usuarios/:usuario_id/password", controllers.AdminResetPassword)
	adminAPI.Patch("/licencias/:usuario_id", controllers.AdminUpdateLicencia)
	adminAPI.Get("/pagos", controllers.AdminListPagos)
	adminAPI.Patch("/pagos/:id", controllers.AdminUpdatePago)
	adminAPI.Get("/config/pagos", controllers.AdminGetConfigPagos)
	adminAPI.Put("/config/precios", controllers.AdminUpdatePrecios)
	adminAPI.Put("/config/soporte", controllers.AdminUpdateSoporte)
	adminAPI.Post("/config/metodos", controllers.AdminCreateMetodoPago)
	adminAPI.Put("/config/metodos/:id", controllers.AdminUpdateMetodoPago)
	adminAPI.Delete("/config/metodos/:id", controllers.AdminDeleteMetodoPago)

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
