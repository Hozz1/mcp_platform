FROM golang:1.27-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /bin/platform ./cmd/platform


WORKDIR /app/migrate
COPY ../internal/storage/migrations/go.mod ./internal/storage/migrations/go.sum ./
RUN go mod download
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /bin/migrate ../internal/storage/migrations/main.go


FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata wget

WORKDIR /app

COPY --from=builder /bin/platform /app/platform
COPY --from=builder /bin/migrate /app/migrate
COPY --from=builder /app/internal/storage/migrations /app/migrations

EXPOSE 8080

ENTRYPOINT ["/app/platform"]