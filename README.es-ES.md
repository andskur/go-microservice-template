

# go-microservice-template

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](./LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go)](https://go.dev/)

Una plantilla mínima de microservicios en Go con conexión CLI de Cobra/Viper, versionamiento impulsado por ldflags, registro de actividad con logrus, objetivos de Makefile, pruebas y CI/CD con GitHub Actions (generación/lint/pruebas/construcción en PRs/main más lanzamientos auto-etiquetados con semver en `main`). La estructura es intencionalmente simple para que puedas integrar tus cargas de trabajo de ejecución rápidamente.

## Inicio rápido
- Requisitos: Go 1.26+, GNU `make`. Docker es opcional (construcción de imagen, `make lint-docker`).
- Clona y crea tu rama: `git checkout -b feature/your-branch`.
- Generar código: `make generate` (protobuf + swagger; el código generado no se commitea, ver [Generación de código](#generación-de-código)).
- Compilar: `make build` (binario `./microservice-template`).
- Ejecutar: `make run` (invoca `go run -race cmd/microservice-template.go serve`).
- Versión: `./microservice-template --version`.
- Lint: `make lint` (golangci-lint v2 fijado) o `make lint-docker` (misma versión en Docker).
- Vulnerabilidades: `make vuln` (govulncheck fijado; solo vulnerabilidades alcanzables).
- Probar: `make test` (detector de carreras) o una prueba única `go test ./... -run TestName -count=1`.
- Generar + probar: `make test-with-gen` (ejecuta la generación de proto y swagger primero).
- Generar + lint: `make lint-with-gen` (ejecuta la generación de proto y swagger primero).
- Pruebas gRPC: `make test-grpc` (ejecuta el paquete gRPC incluyendo integración).
- Pruebas HTTP: `make test-http` (ejecuta las pruebas del paquete HTTP).
- Cobertura: `make test-coverage` (escribe `coverage.out`).
- Deps ordenadas: `make tidy`; actualizar deps: `make update`.
- Inicio rápido HTTP: consulta [docs/HTTP_SWAGGER_GUIDE.md](./docs/HTTP_SWAGGER_GUIDE.md); habilita con `HTTP_ENABLED=true`, genera la API con `make generate-api`, prueba con curl.
- Inicio rápido gRPC: consulta [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md); habilita con `GRPC_ENABLED=true`, prueba con grpcurl; usa protocolos compartidos desde `https://github.com/andskur/protocols-template.git`.

### Renombrar el proyecto
- Comando: `make rename NEW_NAME=my-service` o `make rename NEW_NAME=github.com/your-org/my-service` (parámetro requerido).
- NEW_NAME es una ruta de módulo Go (se admiten dominios con puntos y elementos con mayúsculas); su último elemento se convierte en el nombre del binario y debe contener solo letras minúsculas, dígitos y guiones.
- Actualizaciones: ruta del módulo e importaciones, vars del Makefile, archivo de entrada, `Use` raíz de Cobra, Dockerfile (`COPY` y `ENTRYPOINT`), entradas del binario en `.gitignore`/`.dockerignore`, nombre de la base de datos de desarrollo (`<nombre>_dev` en docker-compose, Makefile y config), `go_package` del proto de ejemplo, `go_package_prefix` de buf, documentación, remote opcional de git (`NEW_REMOTE=...`).
- El código generado nunca se edita en el lugar: rename lo elimina y ejecuta `make generate`, por lo que da igual ejecutar `make generate` antes o después de `make rename`.
- Verifica después del renombrado: `go build ./... && go test -race ./...`, `docker build .`, `./<nuevo-binario> --version`.

## Características
- Simple, pequeña huella usando libs estándar más Cobra/Viper/logrus.
- **Sistema de módulos** para componentes opcionales (repositorio, servicio, HTTP, servidor gRPC, clientes gRPC con nombre, WebSocket, NATS JetStream, puerto de salud).
- **API REST HTTP** con enfoque de especificación Swagger/OpenAPI primero usando go-swagger.
- **API gRPC** con generación de código de buffers de protocolo y chequeos de salud.
- Metadatos de versión inyectados vía ldflags (`pkg/version`).
- Registro estructurado vía singleton `pkg/logger`.
- Objetivos Makefile para build/run/lint/test/tidy/update/generate.
- Pipeline CI: generate/lint/test/build/vulncheck en PRs y `main`; pipeline de lanzamiento auto-etiqueta (semver `vX.Y.Z`) en `main`, publica un lanzamiento en GitHub y, si hay un registro configurado, publica la imagen con la misma etiqueta.
- Pruebas incluidas para conexión CLI, valores predeterminados de config, versionamiento, singleton logger, helpers, módulos HTTP y gRPC.
- Amigable para renombrar: un solo nombre de marcador de posición con objetivo automatizado `make rename`.

## Estructura del proyecto
```
go-microservice-template/
├── api/                        # Especificación Swagger/OpenAPI + API protobuf de ejemplo (api/proto)
├── cmd/                        # Entrada CLI + comandos
├── config/                     # Predeterminados de Viper y esquema
├── db/migrations/              # Archivos de migración de base de datos (golang-migrate)
├── docs/                       # Guías (HTTP_SWAGGER, GRPC, WEBSOCKET, NATS, MODULE_DEVELOPMENT, TEMPLATE_SYNC)
├── internal/
│   ├── application.go          # Conexión de App + registro de módulos
│   ├── grpc/                   # Módulo gRPC (servidor, interceptores, manejadores)
│   ├── grpcclient/             # Módulos cliente gRPC con nombre (uno por servicio par; cliente users de ejemplo)
│   ├── health/                 # Puerto de salud en texto plano (sondas de Kubernetes)
│   ├── http/                   # Módulo HTTP (manejadores, middleware, autenticación)
│   ├── module/                 # Interfaz/gestor de módulos
│   ├── nats/                   # Módulo NATS JetStream (opcional)
│   ├── redis/                  # Módulo cliente Redis (opcional)
│   ├── repository/             # Módulo de repositorio (opcional)
│   ├── service/                # Módulo de lógica de negocio
│   ├── websocket/              # Módulo WebSocket (hub, salas, clientes)
│   └── models/                 # Modelos/enums de dominio
├── pkg/                        # Paquetes reutilizables (logger, version, cliente gRPC userservice)
├── protocols/                  # (opcional) protocolos compartidos añadidos con `make proto-setup` (git subtree)
├── scripts/                    # Scripts de automatización (renombrar, sincronización swagger, sincronización de plantilla)
├── buf.gen.yaml                # Generación para ./protocols (override del prefijo go_package)
├── .github/workflows/          # Pipelines CI/CD
├── Dockerfile                  # Construcción de contenedor multi-etapa
├── docker-compose.yml          # Stack local (Postgres, migraciones, Redis, NATS, app)
├── Makefile                    # Objetivos build/run/lint/test/proto/swagger
├── README.md, AGENTS.md        # Documentación y pautas
└── go.mod, go.sum              # Dependencias
```

## Sistema de módulos

Esta plantilla utiliza una **arquitectura basada en módulos** para componentes opcionales. Los módulos proporcionan un ciclo de vida estándar (Init → Start → Stop) y pueden habilitarse/deshabilitarse mediante configuración.

### Módulos disponibles

La plantilla incluye marcadores de posición de configuración para módulos comunes:

| Módulo | Propósito | Clave de Configuración | Estado |
|--------|---------|-----------|--------|
| Repositorio | Persistencia respaldada por base de datos (envuelve conexión DB) | `database` | ✅ Implementado (habilitado cuando `database.enabled` es true) |
| Servicio | Orquestador de lógica de negocio (deps opcionales) | n/a | ✅ Implementado (siempre registrado; repositorio opcional) |
| HTTP | Servidor API REST HTTP con Swagger/OpenAPI | `http` | ✅ Implementado (habilitado cuando `http.enabled` es true) |
| Servidor gRPC | Servidor API gRPC | `grpc` | ✅ Implementado (habilitado cuando `grpc.enabled` es true) |
| Clientes gRPC | Clientes con nombre para llamar a servicios pares, un módulo por cliente | `grpc_clients.<nombre>` | ✅ Implementado (ninguno por defecto; un cliente se activa al definir su dirección) |
| WebSocket | Servidor WebSocket con pub/sub y gestión de salas | `websocket` | ✅ Implementado (habilitado cuando `websocket.enabled` es true) |
| Redis | Cliente Redis (go-redis v9) inyectado en servicio y HTTP | `redis` | ✅ Implementado (habilitado cuando `redis.enabled` es true) |
| NATS JetStream | Trabajos y eventos: streams, publicador con reintentos, workers con consumidores pull durables | `nats` | ✅ Implementado (habilitado cuando `nats.enabled` es true) |
| Puerto de salud | Sondas liveness/readiness en texto plano para Kubernetes | `health` | ✅ Implementado (habilitado cuando `health.enabled` es true) |

### Habilitar módulos

La configuración puede provenir de variables de entorno (recomendado) o un archivo de configuración opcional. Precedencia: flags > env vars > archivo de configuración > predeterminados.

Búsqueda del archivo de configuración:
- `--config /ruta/al/archivo.yaml` (o `CONFIG_FILE=/ruta/al/archivo.yaml`): se lee este archivo y debe existir. Cualquier formato soportado por Viper (yaml, json, toml, ...).
- En otro caso se busca `config.{yaml,yml,json,toml,...}` en `.`, `./config` y `/etc/<nombre-del-binario>`; es opcional.
- Las env vars siempre sobrescriben los valores del archivo (`http.rate_limit.burst` → `HTTP_RATE_LIMIT_BURST`).

**Ejemplo de env (preferido):**
```bash
export DATABASE_ENABLED=true
export DATABASE_DRIVER=postgres
export DATABASE_HOST=localhost
export DATABASE_PORT=5432
```

**Ejemplo de config.yaml (opcional):**
```yaml
database:
  enabled: true
  driver: postgres
  host: localhost
  port: 5432
  # ... otros ajustes
```

- El módulo de repositorio se registra solo cuando `database.enabled` (o `DATABASE_ENABLED`) es `true`.
- El módulo de servicio siempre se registra; si no hay repositorio disponible, las operaciones de base de datos devuelven errores claros.

Consulta `config/scheme.go` para las definiciones de la estructura de configuración.

### Configuración de la base de datos

El módulo de repositorio requiere PostgreSQL cuando está habilitado. Usa [Bun](https://bun.uptrace.dev)
(`github.com/uptrace/bun`) con su driver nativo `pgdriver` y `pgdialect`; la configuración del pool
(`max_open_conns`, `max_idle_conns`, `conn_max_lifetime`) se aplica al pool de `database/sql`.

**Inicio rápido con Docker:**
```bash
docker run --name postgres-dev \
  -e POSTGRES_USER=dev \
  -e POSTGRES_PASSWORD=dev \
  -e POSTGRES_DB=microservice_template_dev \
  -p 5432:5432 \
  -d pgvector/pgvector:0.8.1-pg16
```

Sirve cualquier PostgreSQL 13+. Ninguna migración por defecto usa pgvector; la imagen con pgvector solo
permite probar el ejemplo opcional de [`docs/examples/pgvector`](docs/examples/pgvector/README.md).

**Las migraciones van embebidas en el binario** (`db/migrations/embed.go`) y se aplican con el subcomando
`migrate`, que lee la misma configuración `database.*` (variables `DATABASE_*`, fichero de configuración,
TLS según `ssl_mode`) que el módulo de repositorio. Funciona en la imagen scratch, así que un despliegue puede
ejecutarlo como Job previo (p. ej. un hook PreSync de Argo CD con `<image> migrate up`):
```bash
<binario> migrate up          # aplicar todas las migraciones pendientes
<binario> migrate down N      # deshacer las últimas N migraciones
<binario> migrate version     # mostrar la versión actual
<binario> migrate force V     # fijar la versión tras arreglar un estado "dirty"
```

**Objetivos de migración disponibles** (`DATABASE_HOST`, `DATABASE_USER`, ... cambian los valores locales):
```bash
make migrate-up           # Aplicar todas las migraciones pendientes (go run . migrate up)
make migrate-down         # Deshacer la última migración (N=2 para más)
make migrate-version      # Mostrar versión actual de migración
make migrate-force        # Forzar versión de migración (requiere VERSION=)
make migrate-create       # Crear nueva migración (requiere NAME=; usa el CLI golang-migrate)
make migrate-drop         # Eliminar todas las tablas (⚠️ PELIGRO - requiere confirmación; CLI golang-migrate)
make migrate-install      # Instalar el CLI golang-migrate (solo para migrate-create/migrate-drop)
```

**Desarrollo local con Docker Compose:**
```bash
# Iniciar Postgres y ejecutar `migrate up` con la imagen del servicio antes de arrancar la app
make compose-up

# Detener servicios
make compose-down

# Reiniciar servicios
make compose-restart
```

En producción, ejecuta `<image> migrate up` como Job separado antes de arrancar la nueva versión.

**Numeración de migraciones:** `000001`-`000003` son el esquema de ejemplo de la plantilla; `000002` y `000003`
son el ejemplo de usuarios: un servicio que reemplaza la tabla de usuarios reemplaza ambas. Tras la primera
sincronización, el servicio es dueño de la numeración en `db/migrations`. `000003` reescribe la tabla con un
bloqueo `ACCESS EXCLUSIVE` y lee los valores antiguos como UTC (solo es correcto si el servidor usaba UTC); es una
excepción de la plantilla. Un servicio real con datos usa expand/contract (columna nueva, backfill, cambio, borrar
la antigua).

Claves nuevas: `database.ssl_root_cert` (`DATABASE_SSL_ROOT_CERT`, bundle CA en PEM para `verify-ca`/`verify-full`,
p. ej. RDS), `database.dial_timeout` (`5s`), `database.read_timeout` (`10s`), `database.write_timeout` (`5s`),
`database.migrate_timeout` (`15m`; sustituye a `read_timeout`/`write_timeout` en el subcomando `migrate`).
Los logs del repositorio solo llevan el UUID del usuario, nunca el email. En CI, los tests de integración se
ejecutan contra un servicio Postgres (migraciones up, `down -all`, up).

**Tests de integración del repositorio**: solo se ejecutan si `TEST_DATABASE_URL` apunta a una base migrada:
```bash
TEST_DATABASE_URL="postgres://dev:dev@localhost:5432/microservice_template_dev?sslmode=disable" \
  go test -race -run Integration ./internal/repository
```

### Configuración de la API REST HTTP

El módulo HTTP proporciona una API REST con soporte de especificación Swagger/OpenAPI usando go-swagger.

**Generar código del servidor API desde la especificación** (go-swagger se instala automáticamente en la versión fijada):
```bash
# Validar la especificación swagger
make swagger-validate

# Generar código del servidor desde api/swagger.yaml
make generate-api
```

**Habilitar módulo HTTP:**
```bash
export HTTP_ENABLED=true
export HTTP_HOST=0.0.0.0
export HTTP_PORT=8080
export HTTP_MOCK_AUTH=true  # Para desarrollo local (omite validación JWT)

# Ejecutar el servicio
make run
```

**Probar endpoints HTTP:**
```bash
# Chequeo de salud (endpoint público; /health es un alias de /api/v1/health).
# Devuelve 503 cuando falla el HealthCheck de algún módulo registrado.
curl http://localhost:8080/health

# Obtener usuario por email (requiere auth en producción, modo mock para dev)
curl -H "Authorization: Bearer test-token" \
  "http://localhost:8080/api/v1/users?email=test@example.com"
```

**Objetivos HTTP disponibles:**
```bash
make swagger-validate     # Validar especificación swagger
make generate-api         # Generar código del servidor desde api/swagger.yaml
make swagger-clean        # Eliminar código generado
make test-http           # Ejecutar pruebas del módulo HTTP
```

**Opciones de configuración:**
- `http.enabled` - Habilitar/deshabilitar servidor HTTP (predeterminado: false)
- `http.host` - Host del servidor (predeterminado: 0.0.0.0)
- `http.port` - Puerto del servidor (predeterminado: 8080)
- `http.mock_auth` - Usar autenticación mock para desarrollo (predeterminado: false)
- `http.cors.enabled` - Habilitar CORS (predeterminado: true)
- `http.rate_limit.enabled` - Habilitar limitación de tasa (predeterminado: false)
- `http.rate_limit.requests_per_sec` / `http.rate_limit.burst` - Token bucket por clave (predeterminado: 100.0 / 20)
- `http.rate_limit.backend` - `memory` (por réplica, predeterminado) o `redis` (límites compartidos entre réplicas;
  requiere `redis.enabled=true`)
- `http.rate_limit.fail_open` - Si Redis falla: `true` deja pasar la petición (predeterminado), `false` responde 503; el
  health check del módulo HTTP no depende de Redis
- `http.rate_limit.routes.<nombre>.{rate,period,burst,match}` - Límite por ruta (por `operationId` o `"POST /ruta"`)
- `http.rate_limit.session.header` / `.cookie` - ID de sesión opcional, limitado además de la IP
- `http.rate_limit.client_ip_header` (predeterminado vacío = desactivado; p. ej. `Ali-Cdn-Real-Ip` detrás de
  Alibaba Cloud CDN, solo si el proxy sobrescribe esa cabecera) - Solo se lee si el par TCP está en
  `http.rate_limit.trusted_proxies`; `X-Forwarded-For` solo con `http.rate_limit.trust_forwarded_for=true`
- `http.rate_limit.redis.key_prefix` - Prefijo de las claves en Redis (predeterminado `rl:`)
- `http.rate_limit.idle_ttl` - Elimina los limitadores en memoria de clientes inactivos durante este tiempo (predeterminado: 5m)
- Las respuestas 429 incluyen `Retry-After`
- Los endpoints de salud (`/health`, `/api/v1/health`) nunca tienen limitación de tasa.
- Se limita por IP del cliente (y por sesión, si la hay) y, si la petición está autenticada, también por ID de usuario

**Nota de migración (cambio incompatible): `X-Forwarded-For` ahora es opcional.** Antes se leía `X-Forwarded-For`
siempre que `http.rate_limit.trusted_proxies` estaba configurado. Ahora solo se lee con
`http.rate_limit.trust_forwarded_for: true` (env `HTTP_RATE_LIMIT_TRUST_FORWARDED_FOR=true`). Si configuras
`trusted_proxies` y dependías de `X-Forwarded-For`, actívalo (o configura `http.rate_limit.client_ip_header`).
`trusted_proxies` sin ninguno de los dos ahora falla al arrancar, en vez de poner a todos los clientes detrás del
proxy en un mismo límite.

Para una guía detallada de desarrollo HTTP que incluye agregar nuevos endpoints, autenticación y middleware, consulta [docs/HTTP_SWAGGER_GUIDE.md](./docs/HTTP_SWAGGER_GUIDE.md).

### Configuración del cliente gRPC

El módulo de cliente gRPC permite que un servicio llame a varios servicios gRPC pares, cada uno mediante un **cliente con nombre** (por ejemplo, un gateway que llama a `waitlist`, `oracle` y `notifications`). Los manejadores HTTP o los servicios obtienen un cliente tipado por su nombre, lo que hace esta plantilla ideal para patrones de gateway/BFF (Backend para Frontend).

**Resumen de arquitectura:**
- **Un módulo por cliente**: cada cliente en `grpc_clients.<nombre>` es su propio módulo `grpc-client:<nombre>` (una conexión, su propio Init/Stop y health check en el gestor de módulos y en `/health`).
- **Búsqueda tipada por nombre**: `grpcclient.Client(app.GRPCClients(), "waitlist", waitlistv1.NewWaitlistServiceClient)` devuelve un `waitlistv1.WaitlistServiceClient` sobre la conexión de ese cliente, o `grpcclient.ErrClientNotConfigured`.
- **Cliente de dominio de ejemplo**: `grpcclient.UserClient` envuelve el cliente puro de `pkg/userservice/` (solo tipos proto) y convierte a `internal/models`; el ejemplo HTTP usa el cliente llamado `users`.
- **Independencia del servicio**: La capa de servicio permanece enfocada únicamente en la lógica de negocio local

**Habilitar clientes** (desactivados por defecto; definir una dirección activa el cliente):
```bash
export GRPC_CLIENTS_WAITLIST_ADDRESS="waitlist:9090"
export GRPC_CLIENTS_ORACLE_ADDRESS="oracle:9090"
export GRPC_CLIENTS_ORACLE_TIMEOUT="10s"

# Ejecutar el servicio
make run
```

**Opciones de configuración** (por cliente; env `GRPC_CLIENTS_<NOMBRE>_<CAMPO>`):
- `grpc_clients.<nombre>.address` - Dirección del par (obligatoria)
- `grpc_clients.<nombre>.enabled` - Desactivar un cliente declarado con `false` (predeterminado: true)
- `grpc_clients.<nombre>.timeout` - Deadline por defecto para llamadas unarias sin deadline (predeterminado: "30s"; "0s" = ninguno)
- `grpc_clients.<nombre>.keep_alive.time` - Intervalo de ping keep-alive (predeterminado: "10s")
- `grpc_clients.<nombre>.keep_alive.timeout` - Timeout keep-alive (predeterminado: "1s")
- `grpc_clients.<nombre>.keep_alive.permit_without_stream` - Enviar pings sin streams (predeterminado: true)

Los nombres usan minúsculas, dígitos y `_`, empiezan por una letra y no terminan en `_keep_alive` ni en `_tls`. Un campo desconocido detiene el arranque con un error, tanto en env (`GRPC_CLIENTS_*`) como en el archivo de configuración (`grpc_clients.<nombre>.*`). Las conexiones son sin TLS salvo que se active `tls.enabled` (ver TLS / mTLS).

**Migración desde `grpc_client`:** el bloque único `grpc_client.*` sigue funcionando pero está obsoleto: si está habilitado se registra como el cliente `users` (salvo que exista `grpc_clients.users`). Sustituye `GRPC_CLIENT_ENABLED=true` + `GRPC_CLIENT_ADDRESS=x` por `GRPC_CLIENTS_USERS_ADDRESS=x`. En código, `grpcclient.NewModule(cfg)` pasa a ser `grpcclient.NewModule(nombre, cfg)` e `grpcclient.IClient` ya no incluye métodos de ciclo de vida. El nombre del módulo, que también es la clave del health check, pasa de `grpc-client` a `grpc-client:users` (uno `grpc-client:<nombre>` por cliente). Detalles en el README en inglés.

**TLS / mTLS:** el texto plano es el predeterminado. El servidor (`grpc.tls`), `grpc_client.tls` y cada
`grpc_clients.<nombre>.tls` aceptan `enabled` (false), `cert_file`, `key_file`, `ca_file`,
`require_client_cert` (solo servidor, true; requiere `ca_file`), `server_name` (solo clientes) y
`reload_interval` ("30s"). Los certificados y el bundle de CA se recargan desde disco cuando cambian
(rotación de cert-manager), sin reiniciar. TLS 1.2 como mínimo; una configuración inválida o una clave
desconocida (en el archivo o en `GRPC_TLS_*` / `GRPC_CLIENT_TLS_*` / `GRPC_CLIENTS_*`) falla al arrancar.
Con mTLS, las sondas de Kubernetes usan el puerto de salud en texto plano (`HEALTH_PORT`, `/health`, `/ready`). Variables: `GRPC_TLS_ENABLED`, `GRPC_TLS_CERT_FILE`, `GRPC_CLIENTS_<NOMBRE>_TLS_CA_FILE`, etc.
Detalles en [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md#tls-and-mtls).

**Patrones de integración de manejadores:**

La plantilla demuestra la obtención desde el servicio externo únicamente. Los patrones alternativos están documentados en el código del manejador:

```go
// Patrón 1: Solo externo (implementación actual)
user, err := h.grpcClient.GetUserByEmail(ctx, email)

// Patrón 2: Solo base de datos local (alternativa comentada)
// user, err := h.service.GetUserByEmail(ctx, email)

// Patrón 3: Externo con respaldo local (alternativa comentada)
// user, err := h.grpcClient.GetUserByEmail(ctx, email)
// if err != nil {
//     user, err = h.service.GetUserByEmail(ctx, email)
// }

// Patrón 4: Agregado de ambas fuentes (alternativa comentada)
// externalUser, _ := h.grpcClient.GetUserByEmail(ctx, email)
// localUser, _ := h.service.GetUserByEmail(ctx, email)
// user = mergeUsers(externalUser, localUser)
```

**Probar endpoints:**
```bash
# Requiere user-service externo ejecutándose en la dirección configurada
export HTTP_ENABLED=true
export HTTP_MOCK_AUTH=true
export GRPC_CLIENTS_USERS_ADDRESS="user-service:9090"

make run

# Probar el endpoint
curl -H "Authorization: Bearer test-token" \
  "http://localhost:8080/api/v1/users?email=test@example.com"
```

**Manejo de errores:**
- Devuelve **503 Service Unavailable** cuando el cliente `users` no está configurado
- Mapea errores gRPC: `not found` → 404, `invalid input` → 400, `unavailable` → 503

Para una guía detallada de desarrollo gRPC que incluye agregar nuevos servicios y definiciones proto, consulta [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md).

### Configuración del servidor WebSocket

El módulo WebSocket proporciona comunicación bidireccional en tiempo real con soporte pub/sub y gestión de salas usando `gorilla/websocket`.

**Habilitar módulo WebSocket:**
```bash
export WEBSOCKET_ENABLED=true
export WEBSOCKET_HOST=0.0.0.0
export WEBSOCKET_PORT=8082

# Ejecutar el servicio
make run
```

**Opciones de configuración:**
- `websocket.enabled` - Habilitar/deshabilitar servidor WebSocket (predeterminado: false)
- `websocket.host` - Host del servidor (predeterminado: 0.0.0.0)
- `websocket.port` - Puerto del servidor (predeterminado: 8082)
- `websocket.max_message_size` - Tamaño máximo de mensaje en bytes (predeterminado: 512000)
- `websocket.limits.max_connections` - Límite global de conexiones (predeterminado: 0 = ilimitado)
- `websocket.limits.max_connections_per_room` - Límite por sala (predeterminado: 0 = ilimitado)

**Conectar y probar con wscat:**
```bash
# Instalar wscat
npm install -g wscat

# Conectar
wscat -c ws://localhost:8082/ws

# Suscribirse a una sala
> {"type":"subscribe","room":"notifications"}
< {"type":"subscribed","room":"notifications","data":{"room":"notifications","client_count":1}}

# Publicar en una sala
> {"type":"publish","room":"notifications","data":{"message":"hello"}}

# Difundir a todos los clientes
> {"type":"broadcast","data":{"announcement":"server restart"}}
```

**Tipos de mensaje:**
- `subscribe` - Unirse a una sala
- `unsubscribe` - Salir de una sala
- `publish` - Enviar mensaje a una sala (debes estar suscrito)
- `broadcast` - Enviar mensaje a todos los clientes conectados
- `ping` - Ping de mantenimiento (el servidor responde con `pong`)

**Endpoint de salud:**
```bash
curl http://localhost:8082/health
# Devuelve: {"status":"healthy","clients":5,"rooms":2}
```

Para una guía detallada de desarrollo WebSocket, consulta [docs/WEBSOCKET_GUIDE.md](./docs/WEBSOCKET_GUIDE.md).

### Configuración de Redis

El módulo Redis (`internal/redis/`, go-redis v9) está deshabilitado por defecto (`REDIS_ENABLED=true` para activarlo).
Hace PING en `Init` (por defecto el arranque falla si Redis no responde; `redis.require_on_start=false` permite arrancar
y go-redis reconecta después) y cierra el pool en `Stop`. `HealthCheck` solo refleja el estado del propio módulo (falla
antes de `Init` o tras `Stop`), así que una caída de Redis no devuelve 503 en `/health`; `Ping(ctx)` sirve para
diagnóstico. Los plazos del contexto del llamador limitan cada comando (`ContextTimeoutEnabled`). El cliente se inyecta en los módulos de servicio (`service.WithRedis`) y HTTP
(`http.WithRedis`); es `nil` cuando Redis está deshabilitado. `make compose-up` levanta también un contenedor Redis.
Claves: `redis.address` (`localhost:6379`), `redis.username`, `redis.password`, `redis.db` (`0`), `redis.pool_size`
(`0` = valor por defecto de go-redis), `redis.min_idle_conns` (`0`), `redis.dial_timeout` (`5s`), `redis.read_timeout`
(`3s`), `redis.write_timeout` (`3s`), `redis.tls.enabled` (`false`), `redis.tls.ca_file`, `redis.tls.server_name`, `redis.require_on_start` (`true`).
Las variables de entorno siguen el patrón `REDIS_TLS_CA_FILE`. Consulta la tabla completa en [README.md](./README.md#redis-setup).

### Configuración de NATS JetStream

Módulo opcional para trabajos en segundo plano y eventos (`internal/nats`, deshabilitado por defecto; `NATS_ENABLED=true`,
`NATS_URL=nats://localhost:4222`). Servidor local: `docker compose up -d nats`. En `Init` crea o actualiza los streams y
consumidores durables definidos en el archivo de configuración (`nats.streams`, `nats.consumers`). `Publish` espera el ack
del stream, reintenta con backoff y usa `Nats-Msg-Id` para deduplicar. `RegisterHandler` ejecuta workers: `nil` → Ack,
error → Nak con retraso, `nats.Permanent(err)` o `max_deliver` alcanzado → Term. El contexto de trazas viaja en las
cabeceras. Publicar después del commit puede perder el evento si el proceso muere entre ambos; usa un outbox
transaccional si importa. Los mensajes llevan solo ids; el worker carga el resto de la base de datos. `EnsureStream` y
`EnsureConsumer` crean streams y consumidores desde claves de configuración propias del servicio. El health check
refleja solo el estado propio del módulo (falla antes de `Init` o con la conexión cerrada, no durante una reconexión);
`Ping(ctx)` comprueba si el servidor responde. Usa un solo método de autenticación (preferible `creds_file`); TLS con
`NATS_TLS_CA_FILE`, `NATS_TLS_CERT_FILE` y `NATS_TLS_KEY_FILE`. Las URLs se registran sin credenciales. Detalles y todas las claves en [docs/NATS_GUIDE.md](./docs/NATS_GUIDE.md).

### Puerto de salud (sondas de Kubernetes)

Un pequeño servidor HTTP en texto plano solo para las sondas liveness y readiness del kubelet. Tiene su propio `http.Server`, separado del módulo HTTP de la API, así que las sondas siguen funcionando cuando gRPC y la API HTTP usan mTLS (el kubelet no presenta certificado de cliente). No sirve nada más: **no pongas este puerto en el Service de Kubernetes.**

```bash
export HEALTH_ENABLED=true
export HEALTH_PORT=8081       # predeterminado
make run

curl -i http://localhost:8081/health   # liveness
curl -i http://localhost:8081/ready    # readiness
```

| Endpoint | 200 cuando | 503 cuando |
|----------|------------|------------|
| `GET /health` (liveness) | el proceso está en marcha, también durante el drenaje del apagado | nunca (deja de responder cuando se cierra el listener, lo último del apagado) |
| `GET /ready` (readiness) | el `HealthCheck` de cada módulo pasa | un módulo falla, o empezó el apagado |

El cuerpo es un JSON pequeño con el estado de cada módulo y sin detalles de errores (esos van al log).

Readiness refleja **el estado del propio pod**, nunca la salud de los servicios externos: el cliente gRPC informa sano salvo que esté cerrado, así que la caída de un par no saca de rotación a quienes lo llaman. Un módulo cuya caída no debe fallar `/ready` (p. ej. Redis detrás de un rate limiter fail-open) puede implementar `ReadinessExempter` o listarse en `health.readiness_exempt`: su estado aparece como `failing_exempt`, pero `/ready` sigue en 200.

El módulo de salud se registra primero: **arranca el primero y se detiene el último**. Al apagar, `/ready` pasa a 503 antes de detener cualquier otro módulo; con `health.shutdown_delay`, la app espera ese tiempo (con los transportes aún sirviendo) para que el pod salga de los endpoints del Service antes de cerrar sus listeners.

**Opciones de configuración:**
- `health.enabled` / `HEALTH_ENABLED` - Habilitar el puerto de salud (predeterminado: false)
- `health.host` / `HEALTH_HOST` - Dirección de escucha (predeterminado: 0.0.0.0)
- `health.port` / `HEALTH_PORT` - Puerto (predeterminado: 8081)
- `health.shutdown_delay` / `HEALTH_SHUTDOWN_DELAY` - Tiempo que `/ready` devuelve 503 antes de detener los módulos (predeterminado: 0s; p. ej. `5s`; máximo 30s). Después los módulos tienen sus propios 30s para detenerse, así que `terminationGracePeriodSeconds` debe superar `shutdown_delay` + 30s.
- `health.readiness_exempt` / `HEALTH_READINESS_EXEMPT` - Módulos cuya caída no falla `/ready` (predeterminado: ninguno; en env como lista con comas: `redis,nats`)

Los timeouts del servidor son cortos: 2s para leer, 5s para escribir y 1s para los chequeos de módulos, que se ejecutan en paralelo. Un chequeo que sigue en marcha tras 1s cuenta como fallido (y uno exento sigue sin fallar `/ready`), así que `/ready` responde en ~1s aunque un módulo se cuelgue. Un `timeoutSeconds` de 2 basta.

> El módulo WebSocket usa el puerto 8082 por defecto, así que no choca con el puerto de salud.

Ver [docs/MODULE_DEVELOPMENT.md](./docs/MODULE_DEVELOPMENT.md#kubernetes-probes) para un ejemplo de sondas.

### Agregar módulos personalizados

Consulta [Guía de Desarrollo de Módulos](./docs/MODULE_DEVELOPMENT.md) para crear módulos personalizados. El sistema de módulos proporciona:

- **Ciclo de vida estándar**: Init → Start → Stop con chequeos de salud
- **Inyección de dependencias**: Los módulos dependen entre sí mediante inyección en el constructor (explícita; sin localizador de servicios)
- **Impulsado por configuración**: Habilitar/deshabilitar módulos vía YAML/env vars (el repositorio depende de `database.enabled`; el servicio siempre se registra)
- **Apagado graceful**: Limpieza automática en orden inverso de registro

## Modelos y Enumeraciones
- Ubicación: `internal/models` con etiquetas Bun (`bun:"columna"`) y ganchos para integración con base de datos.
- Validación: implementa `Validate() error` y devuelve `*models.ValidationError` (`Field`, `Message`) para errores estructurados.
- Enums: ints tipados con `String()` y `UserStatusFromString()` insensible a mayúsculas/minúsculas; agrega conversiones proto/JWT más tarde si es necesario.
- Ganchos: `BeforeAppendModel` (Bun) genera claves UUIDv7 y timestamps en INSERT, actualiza `UpdatedAt` en UPDATE y guarda enums como strings; `AfterScanRow` convierte strings de vuelta a enums.
- Los timestamps son columnas `timestamptz` (migración `000003`); una lectura sin resultados devuelve `sql.ErrNoRows` envuelto.
- pgvector (opcional, desactivado por defecto): [`docs/examples/pgvector`](docs/examples/pgvector/README.md) contiene la migración, un modelo `Document` y una consulta de vecinos más cercanos para copiar; la plantilla no compila ni depende de `pgvector-go`.

### Ejemplo: Modelo Usuario
```go
// internal/models/user.go
user := &models.User{
    Email:  "test@example.com",
    Name:   "Jane Doe",
    Status: models.UserActive,
}

if err := user.Validate(); err != nil {
    if verr, ok := err.(*models.ValidationError); ok {
        // error estructurado con contexto de campo
        log.Printf("field=%s msg=%s", verr.Field, verr.Message)
    }
    return err
}
```

### Crear un nuevo modelo (patrón)
```go
// internal/models/widget.go
package models

type Widget struct {
    ID    uuid.UUID
    Name  string
    State WidgetState
}

func (w *Widget) Validate() error {
    if w.Name == "" {
        return newValidationError("name", "is required")
    }
    if w.State < WidgetActive || w.State >= widgetStateUnsupported {
        return newValidationError("state", "invalid value")
    }
    return nil
}
```

### Ejemplo: Enum UserStatus
```go
// internal/models/user_status.go
status := models.UserActive
fmt.Println(status.String()) // "active"

parsed, err := models.UserStatusFromString("DELETED")
if err != nil {
    // valor inválido
}
fmt.Println(parsed == models.UserDeleted) // true
```

### Crear un nuevo enum (patrón)
```go
// internal/models/widget_state.go
package models

type WidgetState int

const (
    WidgetActive WidgetState = iota
    WidgetDisabled
    widgetStateUnsupported
)

var widgetStates = [...]string{
    WidgetActive:   "active",
    WidgetDisabled: "disabled",
}

func (s WidgetState) String() string {
    if s < 0 || int(s) >= len(widgetStates) {
        return ""
    }
    return widgetStates[s]
}

func WidgetStateFromString(v string) (WidgetState, error) {
    for i, r := range widgetStates {
        if strings.EqualFold(v, r) {
            return WidgetState(i), nil
        }
    }
    return widgetStateUnsupported, fmt.Errorf("invalid widget state %q", v)
}
```

## Limitaciones
Esta es una plantilla básica y genérica de microservicios en Go diseñada para proporcionar una estructura clara y herramientas fundamentales. Permanece intencionalmente minimalista.

## Configuración
- Predeterminados: `env` predetermina a `prod` (`config/init.go:setDefaults`).
- Precedencia: flags > env vars > archivo de configuración.
- Nomenclatura de env vars: los puntos se convierten en underscores (reemplazador de Viper).
- Para agregar un campo de configuración:
  ```go
  // config/scheme.go
  type Scheme struct {
      Env  string // existente
      Port int    // nuevo
  }

  // config/init.go
  func setDefaults() {
      viper.SetDefault("env", "prod")
      viper.SetDefault("port", 8080)
  }

  // cmd/root (enlazar una flag)
  cmd.Flags().Int("port", 0, "port to listen on")
  ```
  La precedencia asegurará flag > env > archivo de configuración para `port` también.

## CLI
- Nombre del comando raíz: `microservice-template`.
- Subcomandos: `serve` (gancho de ejecución actual). Agrega más vía `cmd/<nombre>` y regístralos en la raíz.
- Salida de versión: `./microservice-template --version` (ldflags poblan `pkg/version`).
- Ciclo de vida `serve`: `PreRun` registra versión; `RunE` inicializa y sirve, y siempre detiene la app al retornar (diferido). `serve` retorna al recibir una señal de apagado (salida 0) o cuando el servidor de un módulo falla en tiempo de ejecución (módulos que implementan `module.Failer`), en cuyo caso el proceso sale con código distinto de cero.
- Agregar un nuevo comando (ejemplo):
  ```go
  // cmd/health/health.go
  package health

  import "github.com/spf13/cobra"

  func Cmd() *cobra.Command {
      return &cobra.Command{
          Use:   "health",
          Short: "Health probe",
          RunE: func(_ *cobra.Command, _ []string) error {
              // agregar verificaciones aquí
              return nil
          },
      }
  }
  ```
  Regístralo en `cmd/microservice-template.go`: `rootCmd.AddCommand(health.Cmd())`.

## Flujo de trabajo de desarrollo
- Formato: `gofmt` (usado vía herramientas de Go).
- Lint: `make lint` (golangci-lint v2, versión fijada en el Makefile; consulta `.golangci.yml`). Si el golangci-lint fijado no funciona con tu toolchain local de Go, usa `make lint-docker`.
- Pruebas: `make test` (`go test -race ./...`); ejemplo de prueba única `go test ./cmd/root -run TestInitializeConfig -count=1`.
- Compilar: `make build` (CGO deshabilitado; ldflags inyectan info de versión).
- Deps: `make tidy` después de cambios; `make update` para actualizar módulos.

## CI/CD
- Flujos de trabajo: `.github/workflows/ci.yml` y `.github/workflows/release.yml`.
  - CI (`ci.yml`): en PRs y `main`, con Go 1.26 y acciones fijadas por SHA de commit, ejecuta `make generate`, una verificación de `go mod tidy`, validación swagger/buf, `make lint`, `make test` (race), `make build` y `make vuln`; un segundo job construye la imagen Docker (sin publicar) y prueba `/health`.
  - Lanzamiento (`release.yml`): en `main`, vuelve a ejecutar generate/swagger-validate/lint/test/build/vuln, calcula la siguiente etiqueta semver `vX.Y.Z` a partir de los mensajes completos de los commits convencionales desde la última etiqueta (`BREAKING CHANGE`/`tipo!:` → major, `feat` → minor, si no patch; reglas en `scripts/semver-bump.sh`; primer lanzamiento `v1.0.0`), empuja la etiqueta y crea un lanzamiento en GitHub con notas autogeneradas. Después puede publicar la imagen Docker con la misma etiqueta (`REGISTRY`, `REGISTRY_NAMESPACE`, `REGISTRY_USERNAME`, `REGISTRY_PASSWORD`) y actualizar `image.tag` en un repositorio GitOps (`DEPLOY_REPO`, `DEPLOY_TOKEN`); ambos pasos son opcionales y se omiten con un aviso si no están configurados. Sin configuración extra usa solo `GITHUB_TOKEN` y el lanzamiento es solo de código fuente. Detalles en el README en inglés ("Releases and images").
- Protección de ramas (recomendado): exige que las verificaciones de CI pasen antes de fusionar en `main` y limita pushes directos.

## Generación de código
- El código generado (protobuf `*.pb.go`, `internal/http/server`, `internal/http/models`) **no se commitea**. `make generate` es el único punto de entrada y se usa localmente, en CI, en `make rename` y dentro del Dockerfile, así que `git clone && docker build .` funciona sin herramientas locales.
- Todas las herramientas están fijadas en el Makefile (`SWAGGER_VERSION`, `BUF_VERSION`, `PROTOC_GEN_GO_VERSION`, `PROTOC_GEN_GO_GRPC_VERSION`, `MIGRATE_VERSION`, `GOLANGCI_LINT_VERSION`, `GOVULNCHECK_VERSION`) y se instalan en `./bin` en el primer uso (`make tools`).
- Protobuf se genera con `buf` y los plugins locales `protoc-gen-go`/`protoc-gen-go-grpc`: no se necesita `protoc` ni acceso de red al registro de Buf.
- `api/proto/` contiene la API gRPC de ejemplo (`userservice`). Los protocolos compartidos viven en `protocols/` (ver [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md)); `buf.gen.yaml` reescribe su `go_package` para importarlos como `<módulo>/protocols/<ruta>`.

## Docker
- `docker build .` construye desde un checkout limpio: la etapa builder (golang 1.26, fijada por digest) instala las herramientas fijadas, ejecuta `make generate` y `make build`; la imagen final es `scratch` y se ejecuta como usuario sin privilegios.
- Ejemplo: `docker run -p 8080:8080 -e HTTP_ENABLED=true <imagen>` y luego `curl localhost:8080/health`.
- Para usar un archivo de configuración en el contenedor: móntalo y pasa `--config`, p. ej. `docker run -v $PWD/config.yaml:/config.yaml <imagen> serve --config /config.yaml`.

## Versionamiento
- `Makefile` inyecta nombre/etiqueta/commit/rama/remote/fecha de compilación en `pkg/version` vía ldflags.
- `pkg/version` formatea una cadena de versión multi-línea y maneja valores no especificados.
- Ejemplo de salida:
  ```
  Microservice-Template v1.2.3
  Branch main, commit hash: abcdef123
  Origin repository: https://github.com/org/repo
  Compiled at: 2026-01-16 20:58:09 +0000 UTC
  ©2026
  ```

## Registro de actividad (Logging)
- `pkg/logger.Log()` devuelve un logger de logrus con marcas de tiempo completas.
- Ejemplo:
  ```go
  log := logger.Log()
  log.Infof("starting service env=%s", cfg.Env)
  log.Errorf("failed to start: %v", err)
  ```

## Extender la plantilla
> **Nota:** Para renombrar un proyecto existente, consulta la sección [Renombrar el proyecto](#renombrar-el-proyecto) en Inicio rápido.

- Agregar config: actualiza `Scheme`, `setDefaults` y flags de CLI; prueba la binding como en `cmd/root/root_test.go`.
- Agregar comandos: crea `cmd/<nombre>` con `cobra.Command`, regístralo en la raíz en `cmd/microservice-template.go`.
  Después de renombrar el archivo de entrada (ej., `cmd/yourservice.go`), registra nuevos comandos allí.
- Agregar lógica de ejecución: implementa `App.Init/Serve/Stop` con manejo adecuado de contexto/apagado y apagado graceful.
- Agregar pruebas: sigue patrones tabulares; resetea estado global (Viper) en `t.Cleanup`.

## Mantenerse actualizado con los cambios de la plantilla

Este proyecto puede recibir actualizaciones desde la plantilla upstream: [go-microservice-template](https://github.com/andskur/go-microservice-template).

### Configuración inicial (proyectos downstream)
```bash
make template-setup
```
Esto:
- Agrega el remote de la plantilla (`template`)
- Obtiene los últimos cambios de la plantilla
- Crea `.template-version` para rastrear el estado de sincronización

### Verificar actualizaciones
```bash
make template-status
make template-diff       # resumen diff vs template/main
bash scripts/template-sync.sh diff v1.2.0 # diff contra una etiqueta específica
```

### Sincronizar actualizaciones
```bash
make template-fetch      # obtener últimos cambios de la plantilla
make template-sync       # fusionar template/main en la rama actual
bash scripts/template-sync.sh sync v1.2.0 # fusionar una etiqueta específica
```

Después de fusionar:
- Resuelve conflictos manualmente
- Ejecuta pruebas: `make test` (y `make build` si se desea)
- Commit con un mensaje claro (ej., `chore: sync from template v1.2.0`)

### Archivos que probablemente requieran atención durante la sincronización
- `README.md`, `AGENTS.md` (documentación específica del proyecto)
- `internal/application.go` (registro de módulos)
- `config/scheme.go` y `config/init.go` (esquema/predeterminados de configuración)
- `Makefile` (objetivos personalizados)

### Mejores prácticas
- Sincroniza regularmente para reducir conflictos
- Mantén los commits de sincronización separados del trabajo de características
- Revisa `make template-diff` antes de fusionar
- Usa `.template-version` para registrar la última referencia de plantilla sincronizada (se actualiza automáticamente en sincronizaciones exitosas)

## Contribuir
¡Las contribuciones son bienvenidas! No dudes en enviar un Pull Request.

Para pautas de desarrollo y mejores prácticas, consulta [AGENTS.md](./AGENTS.md).

## Licencia
Este proyecto está licenciado bajo la Licencia MIT — consulta el archivo [LICENSE](./LICENSE) para detalles.

## Autor
Copyright (c) 2022 Andrey Skurlatov
