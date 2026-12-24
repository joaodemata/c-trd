# Etapa 0: pine_runner (Rust), el interprete de Pine con el que el backtester ejecuta el pine_code de cada trigger.
# Cargo.lock fija las dependencias y --locked falla si no coincide. gcc y musl-dev los necesita ring (TLS de ureq)
FROM rust:1.100-alpine AS pine
RUN apk add --no-cache gcc musl-dev
WORKDIR /src
COPY tools/pine_runner/Cargo.toml tools/pine_runner/Cargo.lock ./
COPY tools/pine_runner/src ./src
RUN cargo build --release --locked

# Etapa 1: compila y corre vet + tests. Si los tests fallan, la imagen no se construye y no se despliega. Los tests del
# backtest ejecutan el pine_runner real
FROM golang:1.25.4-alpine AS build
WORKDIR /src
COPY --from=pine /src/target/release/pine_runner /usr/local/bin/pine_runner
ENV JM_CTRD_PINE_RUNNER_BIN=/usr/local/bin/pine_runner

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go vet ./... && go test ./...
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/c_trd .
# Runner de los agentes: no corre en el contenedor, el deploy lo copia al host donde esta Claude Code (cron de los jueves en la noche)
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/agent_runner ./cmd/agent_runner
# Backtester: corre dentro del contenedor de la API (docker exec desde el cron del VPS), nunca dentro del servidor
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/backtester ./cmd/backtester

# Etapa 2: imagen final solo con el binario, corre con un usuario sin privilegios
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 ctrd

WORKDIR /app
COPY --from=build /out/c_trd /app/c_trd
COPY --from=build /out/agent_runner /app/agent_runner
COPY --from=build /out/backtester /app/backtester
COPY --from=pine /src/target/release/pine_runner /app/pine_runner
ENV JM_CTRD_PINE_RUNNER_BIN=/app/pine_runner
RUN mkdir -p /app/data/google_trends /app/data/backtests && chown -R ctrd:ctrd /app/data

USER ctrd
EXPOSE 8080
ENTRYPOINT ["/app/c_trd"]
