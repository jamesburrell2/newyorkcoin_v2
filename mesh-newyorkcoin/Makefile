.PHONY: build test run-local docker-build check-data-mainnet run-mainnet-online run-mainnet-offline run-testnet-online run-testnet-offline clean

PROJECT       := mesh-newyorkcoin
DOCKER_IMAGE  := newyorkcoin/rosetta
DOCKER_TAG    := latest

# Go build
build:
	CGO_ENABLED=0 go build -trimpath -o $(PROJECT) .

test:
	go vet ./... && go test ./...

# Run locally (requires a running nycd instance)
run-local:
	MODE=ONLINE NETWORK=MAINNET PORT=8080 LISTEN_ADDRESS=127.0.0.1 EXTERNAL_RPC=true DATA_DIR=./data go run .

# Docker targets. The image is built from the root of the repository, because it
# contains nycd as well.
docker-build:
	cd .. && docker build -t $(DOCKER_IMAGE):$(DOCKER_TAG) -f mesh-newyorkcoin/Dockerfile .

run-mainnet-online:
	docker run -d --rm \
		-e MODE=ONLINE \
		-e NETWORK=MAINNET \
		-e PORT=8080 \
		-p 127.0.0.1:8080:8080 \
		-p 17020:17020 \
		-v nyc-mainnet-data:/data \
		$(DOCKER_IMAGE):$(DOCKER_TAG)

run-mainnet-offline:
	docker run -d --rm \
		-e MODE=OFFLINE \
		-e NETWORK=MAINNET \
		-e PORT=8081 \
		-p 127.0.0.1:8081:8081 \
		$(DOCKER_IMAGE):$(DOCKER_TAG)

run-testnet-online:
	docker run -d --rm \
		-e MODE=ONLINE \
		-e NETWORK=TESTNET \
		-e PORT=8080 \
		-p 127.0.0.1:8080:8080 \
		-p 27020:27020 \
		-v nyc-testnet-data:/data \
		$(DOCKER_IMAGE):$(DOCKER_TAG)

run-testnet-offline:
	docker run -d --rm \
		-e MODE=OFFLINE \
		-e NETWORK=TESTNET \
		-e PORT=8081 \
		-p 127.0.0.1:8081:8081 \
		$(DOCKER_IMAGE):$(DOCKER_TAG)

# Coinbase's own checks (requires rosetta-cli). Payments are only ever tested on
# a private network, so no real NYC is spent.
check-data-mainnet:
	rosetta-cli check:data --configuration-file rosetta-cli-conf/mainnet/config.json

clean:
	rm -f $(PROJECT)
	docker rmi $(DOCKER_IMAGE):$(DOCKER_TAG) 2>/dev/null || true
