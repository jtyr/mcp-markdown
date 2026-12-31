FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" \
    -o /out/mcp-markdown ./cmd/mcp-markdown

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/mcp-markdown /usr/local/bin/mcp-markdown

USER nonroot:nonroot

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/mcp-markdown"]
