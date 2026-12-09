# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
# Smokescreen v1.0.1. Build with the pinned tree's Go module and checksums.
ADD --checksum=sha256:0def5d5f2214522b5bdcbf7e6b11f329bedb5426b663d7b03f707442b5f83cff https://codeload.github.com/stripe/smokescreen/tar.gz/b464c02dc079a541730affa3912dc1252618478f /tmp/smokescreen.tar.gz
RUN tar -xzf /tmp/smokescreen.tar.gz --strip-components=1 && go mod download
# The build-only patch tool applies Sitecard's all-answers DNS policy.
RUN apk add --no-cache patch
COPY reject-mixed-dns.patch /tmp/
RUN patch --fuzz=0 -p1 < /tmp/reject-mixed-dns.patch
COPY main.go ./cmd/sitecard-egress/main.go
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly \
    -tags=sitecard_egress_proxy,smokescreen_no_prometheus -trimpath -ldflags="-s -w" \
    -o /out/smokescreen ./cmd/sitecard-egress

# The distroless image has no shell, so the container health check needs its own binary.
RUN <<'EOF'
set -eu
mkdir -p /tmp/healthcheck
cd /tmp/healthcheck
printf 'module sitecard-egress-healthcheck\n\ngo 1.27\n' >go.mod
cat >main.go <<'GO'
package main

import (
	"net"
	"os"
	"time"
)

func main() {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:4750", 2*time.Second)
	if err != nil {
		os.Exit(1)
	}
	conn.Close()
}
GO
CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -ldflags="-s -w" \
    -o /out/healthcheck .
EOF

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/smokescreen /smokescreen
COPY --from=build /out/healthcheck /healthcheck
COPY --from=build /src/LICENSE.txt /licenses/smokescreen.txt
COPY deny.txt /etc/smokescreen/deny.txt
USER 65532:65532
EXPOSE 4750
ENTRYPOINT ["/smokescreen"]
