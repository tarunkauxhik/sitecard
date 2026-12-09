FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.* ./
RUN go mod download
COPY internal ./internal
COPY cmd/migrate ./cmd/migrate
COPY services/api/cmd ./services/api/cmd
COPY services/api/internal ./services/api/internal
RUN go build -trimpath -ldflags="-s -w" -o /out/api ./services/api/cmd/api && \
    go build -trimpath -ldflags="-s -w" -o /out/healthcheck ./services/api/cmd/healthcheck && \
    go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.source="https://github.com/tarunkauxhik/sitecard"
COPY --from=build /out/api /out/healthcheck /out/migrate /
EXPOSE 8090
ENTRYPOINT ["/api"]
