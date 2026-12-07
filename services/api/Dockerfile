FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.* ./
COPY internal ./internal
COPY services/api/cmd ./services/api/cmd
COPY services/api/internal ./services/api/internal
RUN go build -trimpath -ldflags="-s -w" -o /out/api ./services/api/cmd/api && \
    go build -trimpath -ldflags="-s -w" -o /out/healthcheck ./services/api/cmd/healthcheck

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.source="https://github.com/tarunkauxhik/sitecard"
COPY --from=build /out/api /out/healthcheck /
EXPOSE 8090
ENTRYPOINT ["/api"]
