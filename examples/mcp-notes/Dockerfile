FROM golang:1.27-alpine AS builder

WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /mcp-notes

FROM alpine:3.20
WORKDIR /app
COPY --from=builder /mcp-notes /app/mcp-notes

EXPOSE 8082
CMD ["/app/mcp-notes"]