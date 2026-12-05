# syntax=docker/dockerfile:1

# ---- Frontend (React + Vite) ----
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---- Backend (Go, static binary with the SPA embedded) ----
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist/ ./server/router/frontend/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/beaconcal ./bin/beaconcal \
 && mkdir -p /out/data

# ---- Runtime (no shell, no package manager, runs as non-root 65532) ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/beaconcal /usr/local/bin/beaconcal
COPY --from=build --chown=65532:65532 /out/data /var/opt/beaconcal
ENV BEACONCAL_ADDR=:8081 \
    BEACONCAL_DATA_DIR=/var/opt/beaconcal
VOLUME ["/var/opt/beaconcal"]
EXPOSE 8081
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD ["/usr/local/bin/beaconcal", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/beaconcal"]
