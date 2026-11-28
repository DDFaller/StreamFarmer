FROM rust:1-bookworm AS kick
WORKDIR /source
COPY native/kick-worker ./
RUN cargo build --release --locked

FROM golang:1.26-bookworm AS frontend
WORKDIR /source
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /streampoint.farmer ./cmd/streampoint.farmer

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=frontend /streampoint.farmer /usr/local/bin/streampoint.farmer
COPY --from=kick /source/target/release/desk-kick /usr/local/bin/streampoint-kick
COPY native/kick-worker /usr/share/streampoint.farmer/kick-source
COPY LICENSE /usr/share/streampoint.farmer/LICENSE-MIT
RUN install -d -m 700 /data/streampoint.farmer/profiles/twitch && printf '{"web_bind":"0.0.0.0","web_port":8080}' > /data/streampoint.farmer/profiles/twitch/shared.json && chmod 600 /data/streampoint.farmer/profiles/twitch/shared.json
ENV XDG_CONFIG_HOME=/data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["streampoint.farmer", "--headless"]
