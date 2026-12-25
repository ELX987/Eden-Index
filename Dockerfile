# syntax=docker/dockerfile:1
# Eden Index: single image with the Go API/ingestion server and the built frontend.

# Frontend build. Node 24 LTS satisfies Vite 8's engines (^20.19.0 || >=22.12.0).
FROM node:24-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

# Backend build. Go version matches backend/go.mod's toolchain (1.26.9).
FROM golang:1.27.5-alpine AS backend
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/eden-index ./cmd

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 eden \
    && mkdir -p /data \
    && chown eden /data
COPY --from=backend /out/eden-index /usr/local/bin/eden-index
COPY --from=frontend /src/frontend/dist /app/frontend
USER eden
ENV EDEN_LISTEN=:8080 \
    EDEN_FRONTEND_DIR=/app/frontend \
    EDEN_DB_DRIVER=sqlite \
    EDEN_DB_DSN=/data/eden-index.db
VOLUME /data
EXPOSE 8080
# Readiness probe: /healthz returns 503 when the database is unavailable, and
# BusyBox wget exits non-zero on HTTP error status, so any non-2xx is unhealthy.
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -q -T 4 -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["eden-index"]
