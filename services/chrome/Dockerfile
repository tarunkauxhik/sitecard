FROM node:24-trixie-slim AS download
ARG TARGETARCH
ARG CHROME_VERSION=158.0.8127.107
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl unzip \
    && case "$TARGETARCH" in amd64) platform=linux64 ;; arm64) platform=linux-arm64 ;; *) exit 1 ;; esac \
    && curl --fail --silent --show-error --retry 3 --max-time 180 \
        "https://storage.googleapis.com/chrome-for-testing-public/${CHROME_VERSION}/${platform}/chrome-${platform}.zip" \
        --output /tmp/chrome.zip \
    && unzip -q /tmp/chrome.zip -d /tmp && mv "/tmp/chrome-${platform}" /chrome

FROM node:24-trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates fonts-liberation libasound2t64 libatk-bridge2.0-0t64 libatk1.0-0t64 \
    libcairo2 libcups2t64 libdbus-1-3 libdrm2 libgbm1 libglib2.0-0t64 libnspr4 libnss3 \
    libpango-1.0-0 libx11-6 libxcb1 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxkbcommon0 libxrandr2 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=download /chrome /opt/chrome
COPY relay.mjs /opt/relay.mjs
ENV HOME=/tmp
USER node
CMD ["node", "/opt/relay.mjs"]
