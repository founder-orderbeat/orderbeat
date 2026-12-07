# Build: Go version comes from go.mod (GOTOOLCHAIN=auto fetches it if newer than the image).
FROM golang:1.27-alpine AS builder
ENV GOTOOLCHAIN=auto CGO_ENABLED=0 GOOS=linux
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY backend/ ./backend/
RUN go build -trimpath -ldflags="-s -w" -o /orderbeat-api ./backend

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S orderbeat && adduser -S -G orderbeat -H orderbeat \
 && mkdir -p /var/lib/orderbeat/media && chown orderbeat:orderbeat /var/lib/orderbeat/media
WORKDIR /app
COPY --from=builder /orderbeat-api /app/orderbeat-api
ENV MEDIA_DIR=/var/lib/orderbeat/media
USER orderbeat
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
CMD ["/app/orderbeat-api"]
