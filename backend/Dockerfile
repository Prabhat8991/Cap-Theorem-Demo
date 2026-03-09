FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
RUN export OS="${TARGETOS:-linux}" && \
    export ARCH="${TARGETARCH:-$(go env GOARCH)}" && \
    CGO_ENABLED=0 GOOS="$OS" GOARCH="$ARCH" go build -o /out/cap-node node.go

FROM gcr.io/distroless/base-debian12
COPY --from=build /out/cap-node /cap-node
EXPOSE 8080
ENTRYPOINT ["/cap-node"]
