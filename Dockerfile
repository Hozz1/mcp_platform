FROM golang:1.27-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /bin/platform ./cmd/platform

FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

COPY --from=builder /bin/platform /app/platform
COPY --from=builder /app/internal/storage/migrations /app/migrations

EXPOSE 8080

ENTRYPOINT ["/app/platform"]