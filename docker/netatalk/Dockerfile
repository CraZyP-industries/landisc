# Optional Netatalk AFP sidecar for Classic Mac OS and macOS clients.
# Start it with: docker compose --profile afp up -d
FROM debian:stable-slim
RUN apt-get update && apt-get install -y --no-install-recommends netatalk \
 && rm -rf /var/lib/apt/lists/*
COPY docker/netatalk/afp.conf /etc/netatalk/afp.conf
EXPOSE 548
# afpd in the foreground; -d logs to stderr.
CMD ["/usr/sbin/afpd", "-d", "-F", "/etc/netatalk/afp.conf"]
