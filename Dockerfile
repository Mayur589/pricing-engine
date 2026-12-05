FROM golang:1.27.0-alpine3.24@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOWORK=off GOPROXY=off
COPY go.mod go.sum ./
COPY vendor/ vendor/
COPY src/ src/
RUN go build -mod=vendor -trimpath -buildvcs=false -o /bond-engine ./src/cmd/bond-engine

FROM scratch
WORKDIR /app
COPY --from=build /bond-engine /bond-engine
COPY fixtures/v1/ fixtures/v1/
USER 65532:65532
ENTRYPOINT ["/bond-engine"]
CMD ["batch", "--terms", "fixtures/v1/terms.json", "--calendars", "fixtures/v1/calendars.json", "--market", "fixtures/v1/market.json", "--input", "fixtures/v1/requests.jsonl", "--workers", "4"]
