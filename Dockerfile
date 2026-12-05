# Stage 1: Build Svelte + TypeScript + Vite Mini App
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary with embedded frontend & migrations
FROM golang:1.24-alpine AS go-builder
ENV GOTOOLCHAIN=auto \
    CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=web-builder /src/web/dist ./web/dist
RUN go build -trimpath -ldflags="-s -w" -o /out/pingme ./cmd/pingme

# Stage 3: Minimal production runtime with IANA timezone database & CA certs
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -u 10001 pingme && \
    mkdir -p /app/data/backups && \
    chown -R pingme:pingme /app

WORKDIR /app
COPY --from=go-builder /out/pingme /app/pingme

USER pingme
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/app/pingme", "healthcheck"]

ENTRYPOINT ["/app/pingme"]
CMD ["serve"]
