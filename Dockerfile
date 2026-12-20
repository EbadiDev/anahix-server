FROM golang:1.26-alpine AS builder

RUN apk add --no-cache gcc musl-dev

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -ldflags="-s -w" -o /app/anahix-server ./main.go

FROM alpine:3.19

RUN apk add --no-cache ca-certificates tzdata curl

COPY --from=builder /app/anahix-server /usr/local/bin/anahix-server

RUN mkdir -p /data/uploads/tickets /data/uploads/media /data/etc

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=10s --start-period=15s --retries=3 \
  CMD curl -f http://localhost:8080/healthz || exit 1

ENTRYPOINT ["anahix-server"]
CMD ["run", "--config", "/data/etc/config.yaml"]