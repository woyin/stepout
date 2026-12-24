# syntax=docker/dockerfile:1

FROM golang:1.25-alpine AS builder
WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /stepout .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 -s /sbin/nologin stepout \
    && mkdir -p /data/cache /data/manager \
    && chown -R stepout:stepout /data
COPY --from=builder /stepout /stepout
USER stepout
ENV TZ=UTC \
    CACHE_DIR=/data/cache \
    MANAGER_DATA_DIR=/data/manager \
    PORT=9100
EXPOSE 9100
VOLUME ["/data"]
ENTRYPOINT ["/stepout"]
