# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/stm-taxibus-mcp \
    ./cmd/stm-taxibus-mcp

FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/stm-taxibus-mcp /stm-taxibus-mcp

USER 65532:65532

ENV PORT=8080
EXPOSE 8080

ENTRYPOINT ["/stm-taxibus-mcp"]
