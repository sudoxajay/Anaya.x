# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /app/bin/anayamusic ./cmd/bot

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    ffmpeg \
    tzdata \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=builder /app/bin/anayamusic /app/bin/anayamusic
COPY assets ./assets
RUN mkdir -p downloads logs

CMD ["/app/bin/anayamusic"]
