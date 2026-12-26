FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/mcisback/montago-headless-video-editor/internal/engine.Version=$VERSION" -o /montago ./cmd/montago

FROM alpine:3.22
RUN apk add --no-cache ffmpeg && adduser -D montago
COPY --from=build /montago /usr/local/bin/montago
USER montago
WORKDIR /work
ENTRYPOINT ["montago"]
