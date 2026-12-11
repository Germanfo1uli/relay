FROM golang:1.27.4-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOMAXPROCS=2 GOFLAGS=-p=2
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
COPY packages ./packages
COPY services ./services
RUN go build -trimpath -o /relay-gateway ./cmd/relay-gateway

FROM scratch
COPY --from=build /relay-gateway /relay-gateway
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/relay-gateway"]
