# syntax=docker/dockerfile:1
# Herd daemon image. Used by the test mesh and, later, for home-lab nodes.

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/herd ./cmd/herd

FROM alpine:3.22
# git: Herd reads repos. Pinned loosely so security fixes still land.
RUN apk add --no-cache git ca-certificates \
 && adduser -D -h /home/herd herd
COPY --from=build /out/herd /usr/local/bin/herd
USER herd
WORKDIR /home/herd
HEALTHCHECK --interval=5s --timeout=3s --retries=3 CMD ["herd", "version"]
# No daemon yet, so the node idles. Replace with `herd daemon` once it exists.
CMD ["sleep", "infinity"]
