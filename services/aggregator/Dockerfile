FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.* ./
RUN go mod download
COPY internal ./internal
COPY contracts/*.go contracts/*.json ./contracts/
COPY services/aggregator ./services/aggregator
RUN go build -trimpath -ldflags="-s -w" -o /out/aggregator ./services/aggregator/cmd/aggregator

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.source="https://github.com/tarunkauxhik/sitecard"
COPY --from=build /out/aggregator /
ENTRYPOINT ["/aggregator"]
