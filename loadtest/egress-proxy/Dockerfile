# Local load test only. This is services/egress-proxy plus one allowed address, the load test
# target. The production files are copied unchanged and patched here, never published or deployed.
FROM golang:1.27-alpine AS build
WORKDIR /src
# Keep the Smokescreen pin the same as services/egress-proxy/Dockerfile.
ADD --checksum=sha256:0def5d5f2214522b5bdcbf7e6b11f329bedb5426b663d7b03f707442b5f83cff https://codeload.github.com/stripe/smokescreen/tar.gz/b464c02dc079a541730affa3912dc1252618478f /tmp/smokescreen.tar.gz
RUN tar -xzf /tmp/smokescreen.tar.gz --strip-components=1 && go mod download && apk add --no-cache patch
COPY services/egress-proxy/reject-mixed-dns.patch loadtest/egress-proxy/allow-target.patch /tmp/
RUN patch --fuzz=0 -p1 < /tmp/reject-mixed-dns.patch
COPY services/egress-proxy/main.go ./cmd/sitecard-egress/main.go
RUN patch --fuzz=0 -d cmd/sitecard-egress -p1 < /tmp/allow-target.patch
RUN CGO_ENABLED=0 go build -mod=readonly -tags=sitecard_egress_proxy,smokescreen_no_prometheus \
    -trimpath -ldflags="-s -w" -o /out/smokescreen ./cmd/sitecard-egress

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/smokescreen /smokescreen
COPY services/egress-proxy/deny.txt /etc/smokescreen/deny.txt
USER 65532:65532
ENTRYPOINT ["/smokescreen"]
