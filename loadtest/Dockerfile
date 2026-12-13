# Local load test only. The "loadtest" tag lets one hostname resolve to a private address and
# makes the rate limits configurable, so never publish or deploy this image.
FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.* ./
RUN go mod download
COPY internal ./internal
COPY contracts/*.go contracts/*.json ./contracts/
COPY cmd/migrate ./cmd/migrate
COPY services/api ./services/api
COPY services/worker-fast ./services/worker-fast
COPY services/aggregator ./services/aggregator
RUN mkdir /out && go build -tags loadtest -trimpath -ldflags="-s -w" -o /out/ ./cmd/migrate \
    ./services/api/cmd/api ./services/api/cmd/healthcheck \
    ./services/worker-fast/cmd/worker-fast ./services/aggregator/cmd/aggregator

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/ /
