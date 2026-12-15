# Claude Code (eigene Bridge, mautrix bridgev2): lokale Claude-Code-Sitzungen als Chats im Matrix-Messenger.
# Quelltext hier (go.mod, cmd/, pkg/), siehe README.md. Verschlüsselung über goolm (reines Go), kein libolm.
# CGO bleibt an, weil mxmain go-sqlite3 einbindet.
FROM golang:1.25-bookworm AS builder
WORKDIR /build
# Sparsam bauen: der Pi läuft nebenher voll weiter.
ENV GOMAXPROCS=2 GOFLAGS=-p=2
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY pkg ./pkg
RUN CGO_ENABLED=1 go build -tags goolm -trimpath -ldflags "-s -w -X main.Tag=v0.1.0" -o /claudecode ./cmd/claudecode

FROM debian:bookworm-slim
RUN apt-get update -y && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/*
COPY --from=builder /claudecode /usr/bin/claudecode
# Gleiche UID wie die mautrix-Images; der Datenordner (/data) muss ihr gehören.
USER 1337:1337
WORKDIR /data
# 29342: Appservice (nur Netz matrix), 29343: API für den Mod (per Compose nur im LAN).
EXPOSE 29342 29343
ENTRYPOINT ["/usr/bin/claudecode"]
CMD ["-c", "/data/config.yaml", "-r", "/data/registration.yaml"]
