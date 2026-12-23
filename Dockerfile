# Etapa 1: Compilación del binario estático
FROM golang:1.27-alpine AS builder

WORKDIR /app

# Descargar dependencias primero para aprovechar la caché de capas de Docker
COPY go.mod go.sum ./
RUN go mod download

# Copiar el código fuente y compilar el binario estático optimizado
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app/gms-licencias-api .

# Etapa 2: Imagen final ligera para producción
FROM alpine:latest

# Instalar certificados raíz para conexiones TLS/SSL seguras (requerido por Neon PostgreSQL)
RUN apk --no-cache add ca-certificates

WORKDIR /app

# Copiar únicamente el binario compilado desde la etapa builder
COPY --from=builder /app/gms-licencias-api .

# Puerto dinámico configurable por Render/Railway (valor por defecto 8080)
ENV PORT=8080
EXPOSE $PORT

CMD ["./gms-licencias-api"]
