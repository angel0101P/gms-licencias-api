# Auditoría Técnica Exhaustiva — GMS Licencias API (`esphytechs-api`)

> **Fecha de auditoría:** 2026-12-25  
> **Alcance:** Revisión estática 100% de solo lectura de todos los archivos del repositorio `d:\Proyectos\gms-licencias-api`.  
> **Criterio:** Todos los hallazgos están respaldados directamente por archivo y número de línea verificados en el código fuente.

---

### 1. Inventario, Base de Datos y Contratos HTTP

#### 1.1 Mapa de Carpetas y Archivos

```text
gms-licencias-api/
├── main.go                                 # Punto de entrada, Fiber v2, middlewares, //go:embed y rutas
├── go.mod / go.sum                         # Módulo esphytechs-api (Go 1.27.1)
├── Dockerfile                              # Build multi-stage (golang:1.27-alpine -> alpine:latest + ca-certificates)
├── .dockerignore                           # Excluye .env, .git, .gitignore, *.exe, scripts/
├── .gitignore                              # Excluye .env, binarios e IDEs
├── .env / .env.example                     # Variables PORT, DATABASE_URL, ADMIN_KEY
├── database/
│   └── db.go                               # Pool database/sql + lib/pq, migraciones idempotentes y seed de métodos
├── middleware/
│   └── admin_auth.go                       # Middleware X-Admin-Key con ConstantTimeCompare
├── controllers/
│   ├── auth.go                             # Login, Register, GetLicencia, evaluarVencimientoLicencia
│   ├── pagos.go                            # ReportarPago y GetPagosUsuario
│   ├── config_notificaciones.go            # GetConfigPagos, GetNotificaciones, MarcarNotificacionLeida
│   └── admin.go                            # CRUD usuarios/licencias/pagos/config, ExtenderLicenciaProTx, crearNotificacion
├── admin/
│   └── index.html                          # Panel web SPA embebido (Tailwind CDN + Vanilla JS)
└── scripts/
    └── seed.go                             # Script utilitario para crear usuario de prueba en Neon
```

#### 1.2 Stack Tecnológico y Middleware

- **Lenguaje / Runtime:** Go `1.27.1` (`go.mod:3`).
- **Framework HTTP:** Fiber `v2.52.16` (`github.com/gofiber/fiber/v2`, `go.mod:6`).
- **Base de Datos:** PostgreSQL Serverless en Neon, conectado mediante `database/sql` + `github.com/lib/pq v1.12.3` (`database/db.go:11,28`). Pool configurado con `MaxOpenConns(25)`, `MaxIdleConns(5)` y `ConnMaxLifetime(5m)` (`database/db.go:34-36`).
- **Criptografía:** `golang.org/x/crypto/bcrypt v0.58.0` (hash de contraseñas) y `crypto/subtle` (comparación en tiempo constante de `ADMIN_KEY`).
- **Variables de entorno:** `github.com/joho/godotenv v1.5.1`.
- **Middlewares globales (`main.go:38-40`):**
  1. `logger.New()` — Logging HTTP en consola.
  2. `recover.New()` — Recuperación ante `panic`.
  3. `cors.New()` — CORS con configuración por defecto (`AllowOrigins: "*"`).
- **Middleware de grupo (`main.go:68`):**
  - `middleware.AdminAuth()` aplicado exclusivamente al grupo `/api/v1/admin`.

#### 1.3 Esquema Completo de la Base de Datos

> **Nota crítica de esquema:** Las tablas `usuarios` y `licencias` **no se crean en `database/db.go`**; el servicio asume que ya existen en Neon y solo ejecuta un `ALTER TABLE` sobre `licencias` (`database/db.go:49-53`).

| Tabla | Columnas y Tipos (verificados en código/migraciones) | Restricciones / Índices | Relaciones |
| :--- | :--- | :--- | :--- |
| **`usuarios`** *(preexistente en Neon)* | `id` (`UUID`), `email` (`VARCHAR`), `password_hash` (`VARCHAR`), `nombre_gimnasio` (`VARCHAR`), `creado_en` (`TIMESTAMP`) | PK en `id`; UNIQUE en `email` (inferido de `ON CONFLICT (email)` en `scripts/seed.go:44` y manejo de error `23505` en `controllers/auth.go:236`) | Referenciada por `licencias`, `pagos`, `notificaciones` |
| **`licencias`** *(preexistente + migración `db.go:49-53`)* | `id` (`SERIAL/INT`), `usuario_id` (`UUID`), `tipo_plan` (`VARCHAR`), `estado` (`VARCHAR`), `fecha_inicio_pro` (`TIMESTAMPTZ`), `fecha_vencimiento` (`TIMESTAMP` preexistente / `TIMESTAMPTZ` si se crea nueva), `actualizado_en` (`TIMESTAMP`) | PK en `id`. **Sin índice definido en migraciones sobre `(usuario_id, id DESC)`** | `usuario_id` -> `usuarios(id)` |
| **`pagos`** (`db.go:58-70`) | `id` (`BIGSERIAL`), `usuario_id` (`UUID`), `metodo_pago` (`VARCHAR(50)`), `duracion` (`VARCHAR(20)`), `monto_usd` (`NUMERIC(10,2)`), `referencia` (`VARCHAR(120)`), `datos_emisor` (`TEXT DEFAULT ''`), `estado` (`VARCHAR(20) DEFAULT 'PENDIENTE'`), `creado_en` (`TIMESTAMPTZ DEFAULT NOW()`), `actualizado_en` (`TIMESTAMPTZ DEFAULT NOW()`) | PK en `id`; `CHECK (duracion IN ('1_mes','1_anio'))`; `CHECK (estado IN ('PENDIENTE','APROBADO','RECHAZADO'))`. **Sin UNIQUE en `referencia` ni índices secundarios** | `usuario_id` -> `usuarios(id) ON DELETE CASCADE` |
| **`configuracion_pagos`** (`db.go:77-87`) | `id` (`INT DEFAULT 1`), `precio_mensual_usd` (`NUMERIC(10,2) DEFAULT 15.00`), `precio_anual_usd` (`NUMERIC(10,2) DEFAULT 150.00`), `actualizado_en` (`TIMESTAMPTZ DEFAULT NOW()`) | PK en `id` (patrón singleton `id = 1`) | Ninguna |
| **`metodos_pago`** (`db.go:93-103`) | `id` (`SERIAL`), `codigo` (`VARCHAR(30)`), `nombre` (`VARCHAR(80)`), `datos` (`JSONB DEFAULT '[]'`), `etiqueta_emisor` (`VARCHAR(120)`), `activo` (`BOOLEAN DEFAULT TRUE`), `orden` (`INT DEFAULT 0`), `actualizado_en` (`TIMESTAMPTZ DEFAULT NOW()`) | PK en `id`; `UNIQUE(codigo)` | Ninguna (sin FK desde `pagos.metodo_pago`) |
| **`notificaciones`** (`db.go:111-120`) | `id` (`SERIAL`), `usuario_id` (`UUID`), `titulo` (`VARCHAR(120)`), `mensaje` (`TEXT`), `tipo` (`VARCHAR(20) DEFAULT 'INFO'`), `leida` (`BOOLEAN DEFAULT FALSE`), `creado_en` (`TIMESTAMPTZ DEFAULT NOW()`) | PK en `id`. **Sin índice sobre `(usuario_id, leida, creado_en DESC)`** | `usuario_id` -> `usuarios(id) ON DELETE CASCADE` |

#### 1.4 Inventario Completo de Endpoints HTTP

##### A. Infraestructura y Panel Web

| Método | Ruta | Auth | Payload Esperado | Respuesta Exitosa (JSON / Tipo) | Errores HTTP |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/health` | Pública | Ninguno | `200 OK`: `{"status":"online","service":"gms-licencias-api"}` | — |
| `GET` | `/admin` | Pública (HTML) | Ninguno | `200 OK`: `text/html; charset=utf-8` (`admin/index.html` embebido) | — |

##### B. API Pública / Cliente Wails (`/api/v1`)

| Método | Ruta | Auth | Payload Esperado | Respuesta Exitosa (JSON exacto) | Errores HTTP |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/v1/login` | Pública | `{"email":"...","password":"..."}` | `200 OK`: `{"usuario_id","nombre_gimnasio","tipo_plan","estado_licencia","fecha_inicio_pro","fecha_vencimiento"}` | `400`, `401`, `500` |
| `POST` | `/api/v1/register` | Pública | `{"nombre_gimnasio":"...","email":"...","password":"..."}` | `201 Created`: `{"usuario_id","nombre_gimnasio","tipo_plan":"FREE","estado_licencia":"ACTIVA","fecha_inicio_pro":null,"fecha_vencimiento":null}` | `400`, `409`, `500` |
| `GET` | `/api/v1/licencia/:usuario_id` | **Ninguna** | Param `usuario_id` (UUID) | `200 OK`: `{"usuario_id","tipo_plan","estado_licencia","fecha_inicio_pro","fecha_vencimiento"}` | `400`, `404`, `500` |
| `POST` | `/api/v1/pagos` | **Ninguna** | `{"usuario_id","metodo_pago","duracion":"1_mes"\|"1_anio","monto_usd":number,"referencia","datos_emisor"}` | `201 Created`: `{"id","usuario_id","metodo_pago","duracion","monto_usd","referencia","datos_emisor","estado":"PENDIENTE","creado_en"}` | `400`, `404`, `500` |
| `GET` | `/api/v1/pagos/:usuario_id` | **Ninguna** | Param `usuario_id` (UUID) | `200 OK`: `[ {"id","usuario_id","metodo_pago","duracion","monto_usd","referencia","datos_emisor","estado","creado_en","actualizado_en"} ]` | `400`, `500` |
| `GET` | `/api/v1/config/pagos` | Pública | Ninguno | `200 OK`: `{"precio_mensual_usd","precio_anual_usd","metodos":[{"id","codigo","nombre","datos":[{"etiqueta","valor"}],"etiqueta_emisor","activo":true,"orden","actualizado_en"}]}` | `500` |
| `GET` | `/api/v1/notificaciones/:usuario_id` | **Ninguna** | Param `usuario_id`, query opcional `?no_leidas=true` | `200 OK`: `[ {"id","usuario_id","titulo","mensaje","tipo","leida","creado_en"} ]` (máx. 20) | `400`, `500` |
| `PATCH` | `/api/v1/notificaciones/:id/leer` | **Ninguna** | Param `id` (entero positivo) | `200 OK`: `{"id":number,"leida":true}` | `400`, `404`, `500` |

##### C. API de Administración (`/api/v1/admin/*`) — Header obligatorio `X-Admin-Key`

| Método | Ruta | Auth | Payload Esperado | Respuesta Exitosa (JSON exacto) | Errores HTTP |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/admin/usuarios` | `X-Admin-Key` | Ninguno | `200 OK`: `[ {"usuario_id","nombre_gimnasio","email","tipo_plan","estado_licencia","fecha_inicio_pro","fecha_vencimiento"} ]` | `401`, `500` |
| `POST` | `/api/v1/admin/usuarios` | `X-Admin-Key` | `{"nombre_gimnasio","email","password","tipo_plan":"FREE"\|"PRO","estado":"ACTIVA"\|"VENCIDA"\|"SUSPENDIDA"}` | `201 Created`: `{"usuario_id","nombre_gimnasio","email","tipo_plan","estado_licencia","fecha_inicio_pro":null,"fecha_vencimiento":null}` | `400`, `401`, `409`, `500` |
| `PATCH` | `/api/v1/admin/licencias/:usuario_id` | `X-Admin-Key` | `{"tipo_plan"?: "FREE"\|"PRO", "estado"?: "ACTIVA"\|"VENCIDA"\|"SUSPENDIDA", "duracion"?: "1_mes"\|"1_anio"}` | `200 OK`: `{"usuario_id","tipo_plan","estado_licencia","fecha_inicio_pro","fecha_vencimiento"}` | `400`, `401`, `404`, `500` |
| `GET` | `/api/v1/admin/pagos` | `X-Admin-Key` | Ninguno | `200 OK`: `[ {"id","usuario_id","nombre_gimnasio","email","metodo_pago","duracion","monto_usd","referencia","datos_emisor","estado","creado_en","actualizado_en"} ]` | `401`, `500` |
| `PATCH` | `/api/v1/admin/pagos/:id` | `X-Admin-Key` | `{"accion":"APROBAR"\|"RECHAZAR"}` | `200 OK`: `{"id","estado":"RECHAZADO"}` ó `{"id","estado":"APROBADO","licencia":{...}}` | `400`, `401`, `404`, `409`, `500` |
| `GET` | `/api/v1/admin/config/pagos` | `X-Admin-Key` | Ninguno | `200 OK`: igual a `/api/v1/config/pagos` pero incluye métodos activos e inactivos | `401`, `500` |
| `PUT` | `/api/v1/admin/config/precios` | `X-Admin-Key` | `{"precio_mensual_usd":number,"precio_anual_usd":number}` | `200 OK`: `{"precio_mensual_usd","precio_anual_usd"}` | `400`, `401`, `500` |
| `POST` | `/api/v1/admin/config/metodos` | `X-Admin-Key` | `{"codigo","nombre","datos":[{"etiqueta","valor"}],"etiqueta_emisor","activo"?:bool,"orden":int}` | `201 Created`: objeto `MetodoPago` | `400`, `401`, `409`, `500` |
| `PUT` | `/api/v1/admin/config/metodos/:id` | `X-Admin-Key` | Igual a `POST` (`codigo` opcional en actualización) | `200 OK`: objeto `MetodoPago` | `400`, `401`, `404`, `409`, `500` |
| `DELETE` | `/api/v1/admin/config/metodos/:id` | `X-Admin-Key` | Param `id` (entero positivo) | `200 OK`: `{"deleted":true,"id":number}` | `400`, `401`, `404`, `500` |

---

### 2. Auditoría Módulo por Módulo

#### 2.1 Autenticación y Seguridad

**Funcionamiento actual:**
`POST /api/v1/login` (`controllers/auth.go:79-170`) valida `email` y `password` contra `usuarios.password_hash` usando exclusivamente `bcrypt.CompareHashAndPassword` (`controllers/auth.go:72-75`). Tras autenticar, devuelve los datos del gimnasio y licencia sin emitir ningún token de sesión (JWT o token opaco). Todas las rutas administrativas se protegen con un secreto estático `ADMIN_KEY` comparado mediante `subtle.ConstantTimeCompare` (`middleware/admin_auth.go:22`).

**Fallas / Riesgos / Incoherencias:**
1. **Ausencia total de autenticación en endpoints de cliente (IDOR generalizado)** (`main.go:59-64`):
   - `GET /api/v1/licencia/:usuario_id`, `POST /api/v1/pagos`, `GET /api/v1/pagos/:usuario_id`, `GET /api/v1/notificaciones/:usuario_id` y `PATCH /api/v1/notificaciones/:id/leer` no exigen ningún token de autenticación.
   - Cualquiera con un `usuario_id` puede leer el historial financiero (`referencia`, `datos_emisor`), leer notificaciones privadas o inyectar pagos falsos. En `PATCH /api/v1/notificaciones/:id/leer` (`controllers/config_notificaciones.go:200-235`), el ID es entero secuencial (`SERIAL`), por lo que es trivial enumerar y alterar notificaciones de todos los usuarios sin conocer ningún UUID.
2. **Sin Rate Limiting en toda la API** (`main.go:38-40`, `middleware/admin_auth.go:11-29`):
   - No existe limitación de intentos en `POST /api/v1/login` (fuerza bruta sobre cuentas), `/api/v1/admin/*` (fuerza bruta sobre `ADMIN_KEY`), `POST /api/v1/register` (creación masiva de cuentas basura) ni `POST /api/v1/pagos` (inundación de la cola de aprobación).
3. **CORS abierto a cualquier origen (`*`)** (`main.go:40`):
   - `app.Use(cors.New())` permite peticiones cross-origin desde cualquier sitio web arbitrario.
4. **Sin cabeceras de seguridad HTTP ni timeouts en Fiber** (`main.go:33-40`):
   - Faltan cabeceras como `Content-Security-Policy`, `X-Frame-Options` y `X-Content-Type-Options` (`helmet`).
   - `fiber.New` no define `ReadTimeout`, `WriteTimeout`, `IdleTimeout` ni `BodyLimit` explícito.
5. **Truncamiento / fallo `500` con contraseñas largas y `TrimSpace` sobre contraseñas** (`controllers/auth.go:89,186,216`, `controllers/admin.go:541,588`):
   - `bcrypt.GenerateFromPassword` falla con `bcrypt.ErrPasswordTooLong` si la contraseña supera los 72 bytes, respondiendo `500 Internal Server Error` en lugar de `400 Bad Request`.
   - Aplicar `strings.TrimSpace(req.Password)` modifica silenciosamente contraseñas legítimas con espacios iniciales/finales.
6. **Arranque permisivo ante fallo de Neon y `/health` engañoso** (`database/db.go:39-44`, `main.go:43-48`):
   - Si `DB.Ping()` falla al inicio, solo emite un `log.Printf`, **omite `runMigrations()`** y deja el servidor levantado respondiendo `200 OK` en `/health` sin comprobar conectividad real con la base de datos.

---

#### 2.2 Registro y Gestión de Usuarios/Gimnasios

**Funcionamiento actual:**
`POST /api/v1/register` (`controllers/auth.go:174-288`) y `POST /api/v1/admin/usuarios` (`controllers/admin.go:530-635`) validan campos no vacíos y contraseña `>= 6` caracteres, comprueban existencia previa con `SELECT EXISTS(... WHERE LOWER(email) = LOWER($1))`, hashean con `bcrypt.DefaultCost` y crean `usuarios` + `licencias` dentro de una transacción SQL.

**Fallas / Riesgos / Incoherencias:**
1. **Sin validación de formato de correo ni límites de longitud** (`controllers/auth.go:184-198`, `controllers/admin.go:548-561`):
   - No se valida que `email` sea una dirección válida (ni `net/mail.ParseAddress` ni regex) ni se limitan longitudes máximas de `nombre_gimnasio`, `email` o `referencia` antes de llegar a PostgreSQL (si exceden el `VARCHAR` de la BD devuelven `500` en lugar de `400`).
2. **Creación de cuentas `PRO` sin fecha de vencimiento desde `/admin`** (`controllers/admin.go:617-635`):
   - `AdminCreateUsuario` permite elegir `tipo_plan: "PRO"` y `estado: "ACTIVA"`, pero inserta la licencia con `fecha_inicio_pro = NULL` y `fecha_vencimiento = NULL`. Como `evaluarVencimientoLicencia` exige `fechaVencimiento.Valid` (`controllers/auth.go:61`), estas cuentas quedan como PRO perpetuas sin aviso al administrador.
3. **Inconsistencia entre `Login` (`INNER JOIN`) y `AdminListUsuarios` (`LEFT JOIN LATERAL`)** (`controllers/auth.go:110` vs `controllers/admin.go:213`):
   - Si existe un usuario sin registro en `licencias`, `AdminListUsuarios` lo muestra falsamente como `FREE / ACTIVA` (por `COALESCE`), pero `Login` rechaza su acceso con `401` y `AdminUpdateLicencia` falla con `404`.
4. **Esquema de `usuarios` y `licencias` ausente de las migraciones** (`database/db.go:47-121`):
   - En un despliegue limpio contra una base de datos Neon nueva, `runMigrations()` fallará inmediatamente al intentar ejecutar `ALTER TABLE licencias` y al crear FKs hacia `usuarios(id)`.
5. **Script `scripts/seed.go` duplica licencias en re-ejecuciones** (`scripts/seed.go:56-62`):
   - `usuarios` usa `ON CONFLICT (email) DO UPDATE`, pero `licencias` hace un `INSERT` incondicional cada vez que se corre el script, acumulando filas redundantes para el usuario de prueba.

---

#### 2.3 Gestión de Licencias y Renovaciones

**Funcionamiento actual:**
La activación/extensión PRO centralizada en `ExtenderLicenciaProTx` (`controllers/admin.go:114-199`) bloquea la licencia más reciente con `SELECT ... FOR UPDATE` dentro de una transacción, suma `+30` días (`1_mes`) o `+365` días (`1_anio`) sobre `fecha_vencimiento` si el usuario ya está en `PRO` `ACTIVA` con fecha futura (conservando `fecha_inicio_pro`), o reinicia desde `time.Now().UTC()` en cualquier otro caso. El vencimiento automático ocurre al vuelo mediante `evaluarVencimientoLicencia` (`controllers/auth.go:60-70`) en `Login`, `GetLicencia` y `AdminListUsuarios`.

**Fallas / Riesgos / Incoherencias:**
1. **Condición de carrera crítica en `evaluarVencimientoLicencia`** (`controllers/auth.go:60-70`):
   - El `UPDATE licencias SET estado = 'VENCIDA', actualizado_en = NOW() WHERE id = $1` **no verifica condición en el `WHERE`** (`AND estado = 'ACTIVA' AND fecha_vencimiento < NOW()`) ni se ejecuta dentro de una transacción con bloqueo.
   - Si un cliente consulta `GET /api/v1/licencia/:usuario_id` en el instante en que su licencia venció y simultáneamente un administrador aprueba su pago (`ExtenderLicenciaProTx` establece `ACTIVA` y nueva `fecha_vencimiento`), el `UPDATE` rezagado de `evaluarVencimientoLicencia` sobrescribirá la licencia recién pagada dejándola en `'VENCIDA'`.
2. **Inconsistencia de zonas horarias en `licencias.fecha_vencimiento`** (`database/db.go:49-53`):
   - La migración `ALTER TABLE licencias ADD COLUMN IF NOT EXISTS fecha_vencimiento TIMESTAMP WITH TIME ZONE` no altera una columna ya existente creada como `timestamp without time zone`. Esto genera mezcla entre `fecha_inicio_pro` (`timestamptz`) y `fecha_vencimiento` (`timestamp without time zone`), haciendo que la interpretación de zona horaria dependa de la configuración `TimeZone` de la sesión de PostgreSQL/Neon.
3. **Mezcla de reloj de aplicación (`time.Now().UTC()`) y reloj de base de datos (`NOW()`)** (`controllers/admin.go:154-166,181`):
   - `fecha_inicio_pro` y `fecha_vencimiento` se calculan con el reloj del contenedor Go, mientras `actualizado_en` usa `NOW()` de Neon.
4. **Sobrescritura silenciosa al enviar `tipo_plan: "FREE"` junto a otro `estado`** (`controllers/admin.go:449-454`):
   - `PATCH /api/v1/admin/licencias/:usuario_id` ignora `req.Estado` (por ejemplo `"SUSPENDIDA"`) cuando `req.TipoPlan == "FREE"` y fuerza `estado = "ACTIVA"`.
5. **Escrituras N+1 en `AdminListUsuarios`** (`controllers/admin.go:281-289`):
   - Si hay múltiples licencias vencidas, cada invocación a `GET /api/v1/admin/usuarios` ejecuta un `UPDATE` individual por cada licencia vencida en bucle.
6. **Ausencia de índices en `licencias(usuario_id, id DESC)`** (`database/db.go:47-55`):
   - Tanto `Login`, `GetLicencia`, `ExtenderLicenciaProTx` como `LEFT JOIN LATERAL` en `AdminListUsuarios` filtran por `usuario_id` y ordenan por `id DESC` sin un índice compuesto explícito.

---

#### 2.4 Pagos, Comprobantes y Configuración Remota (`config-pagos` / renovaciones)

**Funcionamiento actual:**
Los clientes consultan precios y métodos activos en `GET /api/v1/config/pagos` (`controllers/config_notificaciones.go:125-135`), reportan pagos manuales en `POST /api/v1/pagos` (`controllers/pagos.go:40-118`) quedando en estado `PENDIENTE`, y el administrador los aprueba o rechaza en `PATCH /api/v1/admin/pagos/:id` (`controllers/admin.go:701-828`) dentro de una transacción con `FOR UPDATE` que llama a `ExtenderLicenciaProTx`.

**Fallas / Riesgos / Incoherencias (Fraude y Doble Acreditación):**
1. **Sin unicidad de referencia de pago (riesgo directo de doble acreditación)** (`database/db.go:58-70`, `controllers/pagos.go:80-95`):
   - La tabla `pagos` no tiene restricción `UNIQUE` sobre `(metodo_pago, referencia)` ni validación en código. Un usuario puede reportar la misma referencia varias veces; el `FOR UPDATE` de `AdminUpdatePago` protege contra doble aprobación del *mismo* `pago.id`, pero **no impide** aprobar dos filas distintas que reutilizan la misma referencia bancaria.
2. **El servidor confía ciegamente en `monto_usd` enviado por el cliente** (`controllers/pagos.go:68-72`):
   - Solo valida `req.MontoUSD <= 0`. No verifica que `monto_usd` coincida con `configuracion_pagos.precio_mensual_usd` o `precio_anual_usd` para la `duracion` solicitada.
3. **Sin validación de `metodo_pago` contra la tabla `metodos_pago`** (`controllers/pagos.go:54-60`):
   - Acepta cualquier cadena arbitraria de hasta 50 caracteres (incluso métodos inactivos o inexistentes).
4. **Sin límite de pagos `PENDIENTE` por usuario** (`controllers/pagos.go:40-118`):
   - Un usuario (o atacante sin auth) puede crear cientos de reportes `PENDIENTE` para el mismo `usuario_id`, saturando la cola del administrador.
5. **Uso de `float64` para valores monetarios** (`controllers/pagos.go:20,30`, `controllers/admin.go:34,834-835`):
   - Representar dinero con `float64` expone a errores de redondeo binario en futuras conciliaciones o cálculos de comisiones.
6. **Borrado físico de `metodos_pago`** (`controllers/admin.go:1066-1091`):
   - `DELETE /api/v1/admin/config/metodos/:id` elimina el registro permanentemente sin comprobar si existen pagos históricos asociados a ese código.

**Evaluación de Preparación para Escalar (`pais` + Webhooks Pasarela LATAM en paralelo a Venezuela):**
- **Nivel de preparación actual: BAJO (requiere refactorización de esquema y arquitectura antes de abrir a LATAM).**
- **Brechas concretas detectadas en el código actual:**
  1. **Sin concepto de `pais` ni moneda:** `usuarios` no tiene `pais`, `configuracion_pagos` es un singleton único (`id = 1`, `database/db.go:77-87`) con precios globales solo en USD, y `metodos_pago` no permite filtrar métodos por país (ej. `VE` -> Pago Móvil/Zelle/Binance; `CO`/`MX`/`CL` -> pasarela automática).
  2. **Tabla `pagos` acoplada solo a reportes manuales:** Carece de columnas clave para webhooks:
     - `origen` (`MANUAL` | `WEBHOOK`), `proveedor` (`STRIPE`, `MERCADOPAGO`, `WOMPI`, etc.).
     - `external_payment_id` con restricción `UNIQUE(proveedor, external_payment_id)` (crítico para **idempotencia**, ya que las pasarelas reintentan webhooks múltiples veces).
     - `moneda` (`USD`, `VES`, `COP`, `MXN`) y `monto_moneda_local`.
     - `webhook_payload JSONB` para trazabilidad/disputas.
  3. **Sin capa de servicio desacoplada:** `ExtenderLicenciaProTx` (`controllers/admin.go:114`) es reutilizable con `*sql.Tx` (punto positivo), pero vive dentro de `controllers/admin.go` y asume siempre incrementos fijos de `30`/`365` días, sin aceptar una fecha de vencimiento autoritativa proveniente de una suscripción en pasarela.
  4. **Sin verificación de firma de webhooks ni gestión de reembolsos/chargebacks:** No existe middleware de verificación HMAC/firma ni flujo para revertir/suspender licencias ante un evento `charge.refunded` o `subscription.canceled`.

---

#### 2.5 Notificaciones y Versionado

**Funcionamiento actual:**
Las notificaciones se almacenan en `notificaciones` (`database/db.go:111-120`), se crean automáticamente dentro de transacciones mediante `crearNotificacion` (`controllers/admin.go:95-107`) al aprobar/rechazar pagos o extender/suspender licencias manualmente, y se consumen desde `GET /api/v1/notificaciones/:usuario_id` y `PATCH /api/v1/notificaciones/:id/leer` (`controllers/config_notificaciones.go:138-235`).

**Fallas / Riesgos / Incoherencias:**
1. **Módulo de Versionado y Alertas de Actualización completamente inexistente:**
   - No existe ninguna tabla, controlador ni endpoint en todo el proyecto para gestionar versiones de GMS (Wails), versión mínima soportada, changelog ni alertas de actualización obligatoria/opcional.
2. **IDOR crítico en lectura y marcado de notificaciones** (`controllers/config_notificaciones.go:138-235`):
   - `PATCH /api/v1/notificaciones/:id/leer` solo recibe `:id` (entero autoincremental) y no valida propiedad del usuario, permitiendo marcar como leídas notificaciones ajenas.
3. **Eventos clave sin notificación automática:**
   - `evaluarVencimientoLicencia` (`controllers/auth.go:60-70`) cambia una licencia a `VENCIDA` sin generar notificación de aviso.
   - `AdminUpdateLicencia` (`controllers/admin.go:449-461`) no notifica al cambiar manualmente a `VENCIDA` o al degradar a `FREE`.
4. **Sin paginación, sin limpieza/retención y sin índice:**
   - `GET /api/v1/notificaciones/:usuario_id` usa `LIMIT 20` fijo sin paginación ni acción "marcar todas como leídas", y carece de índice en `(usuario_id, leida, creado_en DESC)`.

---

#### 2.6 Panel Admin / Endpoints Administrativos

**Funcionamiento actual:**
`GET /admin` sirve `admin/index.html` embebido con `//go:embed` (`main.go:19-20,50-53`). El panel pide `ADMIN_KEY`, la valida llamando a `/api/v1/admin/usuarios`, `/api/v1/admin/pagos` y `/api/v1/admin/config/pagos`, y la almacena en `sessionStorage` (`admin/index.html:410,1152`). Permite gestionar gimnasios, aprobar/rechazar pagos y configurar precios/métodos de pago.

**Fallas / Riesgos / Incoherencias:**
1. **XSS basado en DOM en atributo `onclick` de `admin/index.html:796`**:
   - Código real: `onclick="deleteMetodo(${m.id}, '${escapeHtml(m.nombre)}')"`.
   - Aunque `escapeHtml` convierte `'` en `&#39;`, el parser HTML decodifica `&#39;` de vuelta a `'` antes de evaluar el manejador JavaScript. Un método con `'` en su nombre (ej. `Cuenta's` o payload malicioso) rompe la sintaxis o ejecuta JS arbitrario con acceso total a `sessionStorage.getItem('gms_admin_key')`.
2. **Sin auditoría de cambios ni identidad de operador (`middleware/admin_auth.go`, `controllers/admin.go`)**:
   - Existe una sola `ADMIN_KEY` global compartida. No hay tabla de `audit_logs` que registre qué operador aprobó un pago, cambió precios o suspendió un gimnasio, ni cuándo ni desde qué IP.
3. **Dependencia de CDN externo sin SRI en panel privilegiado (`admin/index.html:7`)**:
   - `<script src="https://cdn.tailwindcss.com"></script>` ejecuta JavaScript de un tercero sin atributo `integrity` (SRI) en la misma página donde se maneja `ADMIN_KEY` en `sessionStorage`.
4. **Riesgo de doble envío en botones de acción rápida (`admin/index.html:564-595,1030-1042`)**:
   - Los botones `+1 Mes`, `+1 Año`, `Suspender`, `FREE`, `Aprobar` y `Rechazar` no se deshabilitan durante el `fetch` ni piden confirmación en acciones destructivas/económicas (como `+1 Año` o `Aprobar`). Un doble clic rápido en `+1 Mes` ejecuta dos `PATCH` válidos y suma 60 días en lugar de 30.
5. **`GET /api/v1/admin/usuarios` y `GET /api/v1/admin/pagos` sin paginación (`controllers/admin.go:203,640`)**:
   - Retornan el 100% de las tablas en memoria y en un único JSON; al escalar a miles de gimnasios/pagos generarán alta latencia y consumo excesivo de RAM tanto en Go como en el navegador.

---

### 3. Matriz Final de Hallazgos (Priorizada)

| Severidad (Crítica/Alta/Media/Baja) | Módulo | Archivo:Línea | Descripción exacta del fallo o incoherencia |
| :--- | :--- | :--- | :--- |
| **Crítica** | Autenticación y Seguridad | `main.go:59-64`, `controllers/auth.go:292`, `controllers/pagos.go:40,122`, `controllers/config_notificaciones.go:138,200` | Ausencia total de autenticación/autorización (JWT/sesión) en endpoints de usuario: IDOR completo para leer licencias, historial de pagos, notificaciones, inyectar pagos falsos y marcar notificaciones ajenas como leídas por ID secuencial. |
| **Crítica** | Pagos y Comprobantes | `database/db.go:58-70`, `controllers/pagos.go:68-95` | Sin restricción `UNIQUE` en referencia de pago (riesgo de doble acreditación PRO), sin validación de `monto_usd` contra `configuracion_pagos` y sin validar que `metodo_pago` exista y esté activo en `metodos_pago`. |
| **Alta** | Licencias y Renovaciones | `controllers/auth.go:60-70` | Condición de carrera en `evaluarVencimientoLicencia`: ejecuta `UPDATE licencias SET estado = 'VENCIDA' WHERE id = $1` sin condición `AND estado = 'ACTIVA' AND fecha_vencimiento < NOW()`, pudiendo sobrescribir a `VENCIDA` una licencia recién renovada concurrentemente. |
| **Alta** | Autenticación y Seguridad | `main.go:38-40`, `middleware/admin_auth.go:11-29` | Ausencia total de rate limiting en `/api/v1/login`, `/api/v1/register`, `/api/v1/pagos` y `/api/v1/admin/*`, permitiendo fuerza bruta contra contraseñas y `ADMIN_KEY` así como spam de registros/pagos. |
| **Alta** | Autenticación y Seguridad | `main.go:40` | CORS configurado con `cors.New()` por defecto (`AllowOrigins: "*"`), permitiendo solicitudes cross-origin desde cualquier dominio externo. |
| **Alta** | Pagos y Escalamiento | `database/db.go:58-103`, `controllers/config_notificaciones.go:54-121` | Esquema no preparado para expansión LATAM ni webhooks automáticos: falta `pais`/`moneda`, `configuracion_pagos` es un singleton rígido (`id=1`), y `pagos` carece de `origen`, `proveedor`, `external_payment_id` (UNIQUE para idempotencia) y firma de webhooks. |
| **Alta** | Notificaciones y Versionado | `main.go:56-65` (todo el proyecto) | Módulo de versionado y alertas de actualización inexistente: no hay tabla ni endpoint para informar versiones de GMS (Wails) ni forzar actualizaciones. |
| **Alta** | Panel Admin | `middleware/admin_auth.go:11-29`, `controllers/admin.go:699-828` | Clave única estática `ADMIN_KEY` sin usuarios administradores ni tabla de auditoría (`audit_logs`) para rastrear quién aprobó pagos, extendió licencias o cambió precios. |
| **Media** | Panel Admin | `admin/index.html:796` | XSS potencial en atributo inline `onclick="deleteMetodo(${m.id}, '${escapeHtml(m.nombre)}')"`: las entidades HTML (`&#39;`) se decodifican antes de evaluar JS, permitiendo romper la cadena con `'` y acceder a `ADMIN_KEY` en `sessionStorage`. |
| **Media** | Panel Admin / Seguridad | `admin/index.html:7`, `main.go:33-53` | Carga de script externo `https://cdn.tailwindcss.com` sin Subresource Integrity (SRI) y ausencia de cabeceras de seguridad HTTP (`CSP`, `X-Frame-Options`, `X-Content-Type-Options`). |
| **Media** | Base de Datos / Licencias | `database/db.go:49-53` | `ADD COLUMN IF NOT EXISTS fecha_vencimiento TIMESTAMP WITH TIME ZONE` no modifica la columna preexistente `timestamp without time zone` en Neon, generando inconsistencia de zona horaria respecto a `fecha_inicio_pro` (`timestamptz`). |
| **Media** | Base de Datos / Arranque | `database/db.go:39-44`, `main.go:43-48` | Si `DB.Ping()` falla al iniciar, no aborta ni ejecuta `runMigrations()`, dejando la API levantada y `/health` respondiendo `200 OK` sin comprobar conectividad real a Neon. |
| **Media** | Usuarios y Gimnasios | `controllers/admin.go:617-635` | `AdminCreateUsuario` permite crear usuarios con `tipo_plan: "PRO"` y `estado: "ACTIVA"` con `fecha_vencimiento = NULL`, generando cuentas PRO perpetuas que nunca vencen. |
| **Media** | Autenticación / Inputs | `controllers/auth.go:89,186,216`, `controllers/admin.go:541,588` | Sin validación de formato de correo ni longitudes máximas; contraseñas > 72 bytes provocan `500` en `bcrypt`, y `TrimSpace` altera contraseñas con espacios en extremos. |
| **Media** | Pagos | `controllers/pagos.go:20,30`, `controllers/admin.go:34,834-835` | Montos y precios manipulados como `float64` en Go en lugar de centavos (`int64`) o tipo decimal exacto. |
| **Media** | Panel Admin / Rendimiento | `controllers/admin.go:281-289`, `controllers/admin.go:203,640` | Patrón de escrituras N+1 en `AdminListUsuarios` al marcar vencidas una por una, y ausencia de paginación en listados de usuarios y pagos. |
| **Media** | Notificaciones | `controllers/auth.go:60-70`, `controllers/admin.go:449-461` | No se genera notificación al vencer una licencia automáticamente, ni al cambiar manualmente a `VENCIDA` o degradar a `FREE`. |
| **Media** | Base de Datos | `database/db.go:47-121` | Tablas base `usuarios` y `licencias` no están definidas en `runMigrations()`, impidiendo levantar el proyecto desde cero en una instancia vacía de PostgreSQL. |
| **Baja** | Base de Datos / Rendimiento | `database/db.go:47-121` | Ausencia de índices secundarios en `licencias(usuario_id, id DESC)`, `pagos(usuario_id, creado_en DESC)`, `pagos(estado, creado_en DESC)` y `notificaciones(usuario_id, leida, creado_en DESC)`. |
| **Baja** | Panel Admin / UX | `admin/index.html:564-595,1030-1042` | Botones `+1 Mes`, `+1 Año`, `Aprobar` y `Rechazar` no se bloquean durante peticiones en vuelo ni solicitan confirmación; un doble clic en `+1 Mes` acumula 60 días. |
| **Baja** | Servidor HTTP | `main.go:33-35` | `fiber.New` sin configuración explícita de `ReadTimeout`, `WriteTimeout`, `IdleTimeout` ni `BodyLimit`. |
| **Baja** | Licencias | `controllers/admin.go:449-454` | Enviar `{ "tipo_plan": "FREE", "estado": "SUSPENDIDA" }` ignora silenciosamente el estado y fuerza `ACTIVA`. |
| **Baja** | Usuarios / Licencias | `controllers/auth.go:110` vs `controllers/admin.go:213` | `Login` usa `INNER JOIN licencias` mientras `AdminListUsuarios` usa `LEFT JOIN LATERAL` con `COALESCE`: un usuario sin fila en `licencias` aparece activo en `/admin` pero recibe `401` al iniciar sesión y `404` al editar licencia. |
| **Baja** | Configuración de Pagos | `controllers/admin.go:1066-1091` | `DELETE /api/v1/admin/config/metodos/:id` realiza borrado físico sin verificar referencias históricas en `pagos.metodo_pago`. |
| **Baja** | Scripts de Desarrollo | `scripts/seed.go:30-31,56-62` | Credenciales fijas (`test@gms.com` / `admin123`) y creación duplicada de filas en `licencias` en cada re-ejecución del script. |
