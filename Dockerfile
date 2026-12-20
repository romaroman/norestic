FROM --platform=$BUILDPLATFORM node:24-alpine AS assets
WORKDIR /src
COPY package*.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/ web/
COPY --from=assets /src/web/static/vendor/ web/static/vendor/
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /norestic ./cmd/norestic

FROM alpine:3.24
RUN apk add --no-cache restic rclone ca-certificates openssh-client tzdata \
    && addgroup -g 1000 norestic && adduser -D -u 1000 -G norestic norestic \
    && mkdir /data && chown norestic:norestic /data
COPY --from=build /norestic /usr/local/bin/norestic
COPY LICENSE /usr/share/doc/norestic/LICENSE
LABEL org.opencontainers.image.title="Norestic" \
      org.opencontainers.image.description="Restic backup monitor derived from Restic Explorer" \
      org.opencontainers.image.licenses="MIT"
ENV NORESTIC_ADDR=:8080 NORESTIC_DATA=/data HOME=/home/norestic TZ=UTC
USER 1000:1000
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s CMD wget -qO- http://127.0.0.1:8080/live || exit 1
ENTRYPOINT ["/usr/local/bin/norestic"]
