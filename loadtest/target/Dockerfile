FROM nginx:1.30.9-alpine
# HTTPS answers with a self-signed certificate, so the TLS check does a full handshake.
RUN apk add --no-cache openssl && \
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 \
      -subj /CN=target.loadtest.test -addext subjectAltName=DNS:target.loadtest.test \
      -keyout /etc/nginx/target.key -out /etc/nginx/target.crt
COPY nginx.conf delay.js /etc/nginx/
COPY index.html /usr/share/nginx/html/index.html
