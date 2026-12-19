# Acceptance-preview image: the Hub binary (embedded SPA) plus the preview
# entrypoint. The binary is built from the PR source by preview.sh and copied
# into the build context, so the image is exactly the PR code under review.
#
# Build context (created by preview.sh):
#   agent-groups      linux/amd64 hub binary, web UI embedded
#   entrypoint.sh     this directory
FROM alpine:3.20

RUN apk add --no-cache ca-certificates curl tzdata

COPY agent-groups /usr/local/bin/agent-groups
COPY entrypoint.sh /preview/entrypoint.sh
RUN chmod 0755 /preview/entrypoint.sh

# Hub HTTP API + SPA. Published on the Docker host only on 127.0.0.1; Caddy
# terminates TLS on the public 9000-9100 port and proxies here.
EXPOSE 4517

ENTRYPOINT ["/preview/entrypoint.sh"]
