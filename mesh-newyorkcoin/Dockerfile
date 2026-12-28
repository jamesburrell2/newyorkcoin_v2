# Copyright (c) 2024-2026 The NewYorkCoin Core developers
# Forked from coinbase/mesh-bitcoin Dockerfile.

# Build from the root of the repository:
#   docker build -t newyorkcoin/rosetta -f mesh-newyorkcoin/Dockerfile .

# Build nycd from source
FROM ubuntu:22.04 AS nycd-builder

RUN apt-get update && apt-get install -y \
    build-essential \
    libtool \
    autotools-dev \
    automake \
    pkg-config \
    bsdmainutils \
    python3 \
    libssl-dev \
    libevent-dev \
    libboost-system-dev \
    libboost-filesystem-dev \
    libboost-chrono-dev \
    libboost-test-dev \
    libboost-thread-dev \
    libdb5.3-dev \
    libdb5.3++-dev \
    libsqlite3-dev \
    libzmq3-dev \
    libfmt-dev \
    && rm -rf /var/lib/apt/lists/*

# Copy the NYC Core source tree
COPY . /newyorkcoin-core/

WORKDIR /newyorkcoin-core

RUN ./autogen.sh && \
    ./configure \
        --disable-tests \
        --disable-bench \
        --disable-gui-tests \
        --without-gui \
        --without-miniupnpc \
        --with-incompatible-bdb \
    && make -j$(nproc)

# Build the mesh-newyorkcoin Go service
FROM golang:1.27-bookworm AS mesh-builder

WORKDIR /app

# Copy Go module files and download dependencies first (Docker layer cache)
COPY mesh-newyorkcoin/go.mod mesh-newyorkcoin/go.sum ./
RUN go mod download

# Copy all Go source
COPY mesh-newyorkcoin/ ./

RUN CGO_ENABLED=0 go build -trimpath -o mesh-newyorkcoin .

# Final minimal image
FROM ubuntu:22.04

RUN apt-get update && apt-get install -y \
    libevent-dev \
    libboost-system-dev \
    libboost-filesystem-dev \
    libboost-chrono-dev \
    libboost-thread-dev \
    libdb5.3++ \
    libsqlite3-0 \
    libzmq5 \
    libfmt-dev \
    ca-certificates \
    && rm -rf /var/lib/apt/lists/*

# Create app and data directories
RUN useradd --system --home-dir /data --shell /usr/sbin/nologin nyc \
    && mkdir -p /app /data && chown nyc:nyc /data && chmod 700 /data

# Copy compiled binaries
COPY --from=nycd-builder /newyorkcoin-core/src/nycd /app/nycd
COPY --from=nycd-builder /newyorkcoin-core/src/nyc-cli /app/nyc-cli
COPY --from=mesh-builder /app/mesh-newyorkcoin /app/mesh-newyorkcoin

# Copy config files
COPY mesh-newyorkcoin/newyorkcoin-mainnet.conf /app/newyorkcoin-mainnet.conf
COPY mesh-newyorkcoin/newyorkcoin-testnet.conf /app/newyorkcoin-testnet.conf
COPY mesh-newyorkcoin/newyorkcoin-regtest.conf /app/newyorkcoin-regtest.conf

# Expose Rosetta API port
EXPOSE 8080

# Expose NYC P2P ports. The RPC port stays private to the container.
EXPOSE 17020 27020

USER nyc
WORKDIR /app

ENTRYPOINT ["/app/mesh-newyorkcoin"]
