# only-signal for a home server (ZimaOS, CasaOS, Unraid, plain Docker). See docs/homelab.md.
# x86-64 only: signal-cli's Java version ships its native library only for that.

FROM golang:1.27-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN go build -trimpath -tags goolm -ldflags "-s -w -X main.version=$VERSION" -o /out/only-signal ./cmd/only-signal

FROM debian:trixie-slim AS signal-cli
# The Java version of signal-cli, not the native one: the native one needs an x86-64-v3
# processor (AVX2), which many small home servers don't have. Keep in step with
# cmd/only-signal/system_windows.go.
ARG SIGNAL_CLI_VERSION=0.14.11
ARG SIGNAL_CLI_SHA256=8653c5eb2b6ca7ba7561a198142b5534b7aa082460e4080afa2968948d969c77
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && rm -rf /var/lib/apt/lists/*
RUN curl -fL --proto '=https' -o /tmp/signal-cli.tar.gz \
      "https://github.com/AsamK/signal-cli/releases/download/v$SIGNAL_CLI_VERSION/signal-cli-$SIGNAL_CLI_VERSION.tar.gz" \
 && echo "$SIGNAL_CLI_SHA256  /tmp/signal-cli.tar.gz" | sha256sum --check --quiet \
 && mkdir -p /out && tar -xzf /tmp/signal-cli.tar.gz -C /out --no-same-owner \
 && mv /out/signal-cli-* /out/signal-cli

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates ffmpeg tzdata openjdk-25-jre-headless \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 1000 --user-group --create-home --home-dir /home/bridge bridge \
 && mkdir -p /app/config/only-signal /app/data/only-signal \
 && chown -R 1000:1000 /app
COPY --from=signal-cli /out/signal-cli /opt/signal-cli
RUN ln -s /opt/signal-cli/bin/signal-cli /usr/local/bin/signal-cli
COPY --from=build /out/only-signal /usr/local/bin/only-signal

# Settings end up in /app/config/only-signal and accounts in /app/data/only-signal,
# so "docker exec only-signal only-signal url" finds them without options.
ENV HOME=/home/bridge XDG_CONFIG_HOME=/app/config XDG_DATA_HOME=/app/data
USER 1000:1000
# Marks the container unhealthy when Signal or signal-cli stops working, since the
# desktop notification the bridge would show on a PC has nowhere to go here.
HEALTHCHECK --interval=2m --timeout=20s --start-period=3m CMD ["only-signal", "status"]
ENTRYPOINT ["only-signal"]
CMD ["run"]
