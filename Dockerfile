FROM --platform=$BUILDPLATFORM golang:1.26 AS builder

WORKDIR /src

ENV CGO_ENABLED=0 GOWORK=off

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
ARG VERSION

# 标签构建与 GoReleaser 一样去掉前缀 v，未指定版本时保留程序的开发版本。
RUN version="${VERSION#v}" && \
    GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w ${version:+-X main.version=$version}" \
    -o /out/ainovel-cli \
    ./cmd/ainovel-cli

FROM alpine:3.22

RUN apk add --no-cache \
    ca-certificates \
    tzdata

WORKDIR /workspace

COPY --from=builder /out/ainovel-cli /usr/local/bin/ainovel-cli

ENTRYPOINT ["ainovel-cli"]
