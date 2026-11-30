FROM golang:1.27.4-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /bin/iptv ./cmd/

FROM alpine:3.24
RUN apk --no-cache add ca-certificates tzdata \
 && adduser -D -H -u 10001 iptv
COPY --from=builder /bin/iptv /iptv
USER iptv
EXPOSE 8080
ENTRYPOINT ["/iptv"]
