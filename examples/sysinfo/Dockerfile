FROM golang:1.27-alpine AS builder

WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /sysinfo .


FROM alpine:3.20
WORKDIR /app
COPY --from=builder /sysinfo /app/sysinfo

EXPOSE 8081
CMD ["/app/sysinfo"]