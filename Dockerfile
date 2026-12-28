# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=0.1.0-mvp
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/landiscd ./cmd/landiscd

FROM debian:stable-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      samba samba-common-bin ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --home /var/lib/landisc --shell /usr/sbin/nologin landisc \
 && mkdir -p /var/lib/landisc /library /etc/landisc /usr/share/landisc
COPY --from=build /out/landiscd /usr/local/bin/landiscd
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
COPY examples/landisc.yaml /etc/landisc/landisc.yaml
COPY dos/LANDISC.BAT /usr/share/landisc/LANDISC.BAT
RUN chmod 0755 /usr/local/bin/entrypoint.sh && chown -R landisc:landisc /var/lib/landisc
VOLUME ["/var/lib/landisc", "/library"]
EXPOSE 445 139 137/udp 138/udp 8080 2323 3260
HEALTHCHECK --interval=30s --timeout=5s CMD ["/usr/local/bin/landiscd", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["serve", "--config", "/etc/landisc/landisc.yaml"]
