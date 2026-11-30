# syntax=docker/dockerfile:1

# ---- build stage -----------------------------------------------------------
FROM golang:1.27-alpine AS builder
WORKDIR /src

# Cache the module graph separately from the sources.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=v1.0.0
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
ARG TARGETOS=linux
ARG TARGETARCH=amd64

ENV CGO_ENABLED=0
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
      -ldflags "-s -w -buildid= \
        -X github.com/Jlz0/XrayX/internal/version.Version=${VERSION} \
        -X github.com/Jlz0/XrayX/internal/version.Commit=${COMMIT} \
        -X github.com/Jlz0/XrayX/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/XrayX .

# ---- runtime stage ---------------------------------------------------------
FROM alpine:3.20

RUN apk --no-cache add tzdata ca-certificates \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && addgroup -S xrayx \
    && adduser -S -G xrayx -H -s /sbin/nologin xrayx \
    && mkdir -p /etc/XrayX \
    && chown xrayx:xrayx /etc/XrayX

COPY --from=builder /out/XrayX /usr/local/bin/XrayX
# Ship the sample assets next to the binary's expected config directory so a
# plain `docker run -v $PWD:/etc/XrayX` works without extra downloads.
COPY --from=builder /src/release/config/dns.json /etc/XrayX/dns.json
COPY --from=builder /src/release/config/route.json /etc/XrayX/route.json
COPY --from=builder /src/release/config/custom_inbound.json /etc/XrayX/custom_inbound.json
COPY --from=builder /src/release/config/custom_outbound.json /etc/XrayX/custom_outbound.json

USER xrayx
WORKDIR /etc/XrayX

# 443/tcp is the placeholder for the node port configured on the panel.
EXPOSE 443/tcp

ENTRYPOINT ["XrayX", "--config", "/etc/XrayX/config.yml"]
