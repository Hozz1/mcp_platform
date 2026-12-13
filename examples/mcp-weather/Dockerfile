FROM golang:1.27-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/mcp-weather ./examples/mcp-weather

FROM alpine:3.20

RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /out/mcp-weather /app/mcp-weather

ENV PORT=8083
EXPOSE 8083

ENTRYPOINT ["/app/mcp-weather"]