# Stage 1: Build static pure-Go binary (CGO_ENABLED=0)
FROM golang:1.27-alpine AS builder

WORKDIR /src

# Copy go.mod/go.sum first to leverage Docker layer cache for dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy application source and compile static Linux binary
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/todo-server ./cmd/server

# Stage 2: Minimal runtime image with CA certificates (required for Turso HTTPS/WSS) and non-root user
FROM alpine:3.21

RUN apk add --no-cache ca-certificates \
    && adduser -D -H -u 10001 appuser \
    && mkdir -p /data \
    && chown appuser:appuser /data

COPY --from=builder /out/todo-server /usr/local/bin/todo-server

WORKDIR /data
USER appuser
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/todo-server"]
