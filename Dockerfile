# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/landiscd ./cmd/landiscd


# SafeDiscShim is a separate program. Build its fetcher for the build machine.
ARG INCLUDE_SAFEDISCSHIM=true
RUN mkdir -p /out/safediscshim && \
    case "$INCLUDE_SAFEDISCSHIM" in \
      true) \
        CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -trimpath -o /tmp/fetch-safediscshim ./cmd/landiscd && \
        /tmp/fetch-safediscshim fetch-safediscshim --dir /out/safediscshim \
        || { echo "ERROR: SafeDiscShim 0.9.0 could not be downloaded or verified. Check access to GitHub, or rebuild with --build-arg INCLUDE_SAFEDISCSHIM=false to omit it." >&2; exit 1; } \
        ;; \
      false) echo "SafeDiscShim omitted because INCLUDE_SAFEDISCSHIM=false." ;; \
      *) echo "ERROR: INCLUDE_SAFEDISCSHIM must be true or false." >&2; exit 1 ;; \
    esac && chmod 0755 /out/safediscshim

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
COPY --from=build /out/safediscshim /usr/share/landisc/safediscshim
ENV LANDISC_SAFEDISCSHIM_DIR=/usr/share/landisc/safediscshim
RUN chmod 0755 /usr/local/bin/entrypoint.sh && chown -R landisc:landisc /var/lib/landisc
VOLUME ["/var/lib/landisc", "/library"]
EXPOSE 445 139 137/udp 138/udp 8080 2323 3260
HEALTHCHECK --interval=30s --timeout=5s CMD ["/usr/local/bin/landiscd", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["serve", "--config", "/etc/landisc/landisc.yaml"]
