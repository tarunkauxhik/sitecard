FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.* ./
RUN go mod download
COPY internal ./internal
COPY services/worker-fast ./services/worker-fast
RUN go build -trimpath -ldflags="-s -w" -o /out/worker-fast ./services/worker-fast/cmd/worker-fast

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.source="https://github.com/tarunkauxhik/sitecard"
COPY --from=build /out/worker-fast /
ENTRYPOINT ["/worker-fast"]
