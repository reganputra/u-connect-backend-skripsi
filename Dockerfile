FROM golang:1.26-alpine AS builder
WORKDIR /src

# Cache dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy source and build server + migration CLI
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w" -o /server ./main.go && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w" -o /migrate ./cmd/migrate

FROM alpine:3.20
RUN apk add --no-cache ca-certificates && \
    adduser -D -H -u 10001 appuser
WORKDIR /app
COPY --from=builder /server /app/server
COPY --from=builder /migrate /app/migrate
RUN chown -R appuser:appuser /app

USER appuser

# Expose the default port (can be overridden by PORT / APP_PORT at runtime)
EXPOSE 8080

ENV APP_PORT=8080 \
    GOMEMLIMIT=512MiB

CMD ["/app/server"]
