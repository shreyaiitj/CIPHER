#!/usr/bin/env bash
# Stage-timed live Anvil EVM end-to-end payment workflow benchmark for CIPHER.
# Leaves tests/e2e/payment_transfer_anvil_e2e.sh completely untouched.
set -euo pipefail
export MSYS_NO_PATHCONV=1
export MSYS2_ARG_CONV_EXCL="*"

SCRIPT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
ROOT="$( cd "$SCRIPT_DIR/../.." && pwd )"
cd "$ROOT"

for cmd in go forge cast anvil; do
    if ! command -v "$cmd" >/dev/null 2>&1; then
        echo "ERROR: '$cmd' is required on PATH." >&2
        exit 1
    fi
done

now_ms() {
    python3 -c "import time; print(int(time.time()*1000))" 2>/dev/null || echo $(( $(date +%s) * 1000 ))
}

compute_sha256() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{print $1}'
    else
        openssl dgst -sha256 "$1" | awk '{print $NF}'
    fi
}

OUT_DIR="$ROOT/benchmarks/results"
mkdir -p "$OUT_DIR"
OUT_JSON="$OUT_DIR/e2e_anvil_timing.json"

TMP_DIRS="store_bench_p1 store_bench_client bench_orig.dat bench_recovered.dat"
TMP_LOGS="bench_provider.log bench_publisher.log bench_consumer.log bench_anvil.log"
PROV_PID=""
ANVIL_PID=""

cleanup() {
    local rc=$?
    [ -n "$PROV_PID" ] && kill "$PROV_PID" 2>/dev/null || true
    [ -n "$ANVIL_PID" ] && kill "$ANVIL_PID" 2>/dev/null || true
    rm -rf $TMP_DIRS $TMP_LOGS bin_bench 2>/dev/null || true
    return "$rc"
}
trap cleanup EXIT

mkdir -p store_bench_p1 store_bench_client bin_bench

T_ALL_START=$(now_ms)

# Stage 0: Build binaries (recorded separately so compile time is never mixed with runtime!)
T0=$(now_ms)
echo "[Stage 0] Building provider, publisher, consumer binaries..."
go build -o bin_bench/provider ./nodes/provider
go build -o bin_bench/publisher ./nodes/publisher
go build -o bin_bench/consumer ./nodes/consumer
T_BUILD=$(( $(now_ms) - T0 ))

# Stage 1: Launch Anvil
T0=$(now_ms)
echo "[Stage 1] Starting local Anvil EVM on 127.0.0.1:8545..."
anvil --port 8545 > bench_anvil.log 2>&1 &
ANVIL_PID=$!
for i in $(seq 1 30); do
    if cast block-number --rpc-url http://127.0.0.1:8545 >/dev/null 2>&1; then
        break
    fi
    sleep 0.5
done
cast block-number --rpc-url http://127.0.0.1:8545 >/dev/null
T_ANVIL_START=$(( $(now_ms) - T0 ))

# Stage 2: Deploy contracts, stake provider, open channel, commit round 1
T0=$(now_ms)
echo "[Stage 2] Deploying contracts & initializing round on Anvil..."
(cd payments && forge script script/Step1_Setup.s.sol --rpc-url http://127.0.0.1:8545 --broadcast > ../bench_deploy.log 2>&1)
T_DEPLOY=$(( $(now_ms) - T0 ))

ENTROPY_ADDR=$(grep -E "CommitRevealEntropy\s+0x" bench_deploy.log | awk '{print $NF}' | tr -d '\r')
PROVIDER_ETH_ADDR="0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
CLIENT_ETH_KEY="0x5de4111afa1a4b94908f83103eb1f1706367c2e68ca870fc3fb9a804cdab365a"
echo "  CommitRevealEntropy: $ENTROPY_ADDR"

# Stage 3: Start Provider (poll until multiaddr appears)
T0=$(now_ms)
echo "[Stage 3] Starting Storage Provider..."
./bin_bench/provider -p 49015 -ws-port 0 -identity ./store_bench_p1/p1.key -store ./store_bench_p1 \
  --eth-rpc http://127.0.0.1:8545 --entropy-addr "$ENTROPY_ADDR" > bench_provider.log 2>&1 &
PROV_PID=$!
PROV_ADDR=""
for i in $(seq 1 40); do
    if grep -q "127.0.0.1/tcp/49015/p2p/" bench_provider.log 2>/dev/null; then
        PROV_ADDR=$(grep "127.0.0.1/tcp/49015/p2p/" bench_provider.log | head -n 1 | awk '{print $NF}' | tr -d '\r')
        break
    fi
    sleep 0.25
done
if [ -z "$PROV_ADDR" ]; then
    echo "ERROR: Provider failed to emit listening multiaddr" >&2
    cat bench_provider.log >&2
    exit 1
fi
T_PROV_READY=$(( $(now_ms) - T0 ))
echo "  Provider Multiaddr: $PROV_ADDR"

# Stage 4: Ingest & Push 128 KiB (4 x 32 KiB chunks)
head -c 131072 </dev/urandom > bench_orig.dat
ORIG_HASH=$(compute_sha256 bench_orig.dat)
T0=$(now_ms)
echo "[Stage 4] Publisher ingesting & pushing 128 KiB payload..."
./bin_bench/publisher -file bench_orig.dat -providers "$PROV_ADDR" -push > bench_publisher.log 2>&1 || { cat bench_publisher.log >&2; exit 1; }
CONTENT_ID=$(sed -r 's/\x1b\[[0-9;]*m//g' bench_publisher.log | grep "ContentID" | tail -n 1 | awk -F':' '{print $2}' | tr -d ' \r\t')
KEY=$(sed -r 's/\x1b\[[0-9;]*m//g' bench_publisher.log | grep "Decryption Key" | tail -n 1 | awk -F':' '{print $2}' | tr -d ' \r\t')
if [ -z "$CONTENT_ID" ] || [ -z "$KEY" ]; then
    echo "ERROR: Failed to parse ContentID/KEY from bench_publisher.log" >&2
    cat bench_publisher.log >&2
    exit 1
fi
T_PUBLISH=$(( $(now_ms) - T0 ))
echo "  ContentID: $CONTENT_ID"

# Stage 5: Consumer download + EIP-712 ticket streaming + decrypt + SHA-256 verify
T0=$(now_ms)
echo "[Stage 5] Consumer downloading with EIP-712 tickets..."
./bin_bench/consumer -p 49025 -ws-port 0 -identity ./store_bench_client/client.key -store ./store_bench_client \
  -d "$PROV_ADDR" -fetch "$CONTENT_ID" -key "$KEY" -out bench_recovered.dat \
  --eth-rpc http://127.0.0.1:8545 --eth-key "$CLIENT_ETH_KEY" \
  --entropy-addr "$ENTROPY_ADDR" --provider-eth-addr "$PROVIDER_ETH_ADDR" > bench_consumer.log 2>&1
T_CONSUME=$(( $(now_ms) - T0 ))

RECOVERED_HASH=$(compute_sha256 bench_recovered.dat)
if [ "$ORIG_HASH" != "$RECOVERED_HASH" ]; then
    echo "ERROR: SHA-256 mismatch!" >&2
    exit 1
fi
TICKET_COUNT=$(grep -c "Received & verified authentic ticket" bench_provider.log || true)
echo "  SHA-256 verified OK | Verified tickets on provider: $TICKET_COUNT"
if [ "$TICKET_COUNT" -eq 0 ]; then
    echo "ERROR: No verified tickets recorded by provider!" >&2
    cat bench_provider.log >&2
    exit 1
fi

# Stage 6: Mine 20 blocks + On-chain settlement (Step2_Settle.s.sol)
T0=$(now_ms)
echo "[Stage 6] Mining 20 blocks & executing on-chain settlement..."
cast rpc anvil_mine 20 --rpc-url http://127.0.0.1:8545 >/dev/null
(cd payments && forge script script/Step2_Settle.s.sol --rpc-url http://127.0.0.1:8545 --broadcast > ../bench_settle.log 2>&1)
T_SETTLE=$(( $(now_ms) - T0 ))

T_WORKFLOW=$(( T_ANVIL_START + T_DEPLOY + T_PROV_READY + T_PUBLISH + T_CONSUME + T_SETTLE ))
T_OFFCHAIN=$(( T_PUBLISH + T_CONSUME ))
T_ONCHAIN=$(( T_DEPLOY + T_SETTLE ))

rm -f bench_deploy.log bench_settle.log

cat > "$OUT_JSON" <<EOF
{
  "category": "e2e_local_anvil",
  "chain_id": 31337,
  "payload_bytes": 131072,
  "chunk_size_bytes": 32768,
  "chunk_count": 4,
  "verified_tickets": $TICKET_COUNT,
  "sha256_match": true,
  "build_binaries_ms_excluded": $T_BUILD,
  "stages_ms": {
    "anvil_startup_ms": $T_ANVIL_START,
    "contract_deploy_and_setup_ms": $T_DEPLOY,
    "provider_startup_ms": $T_PROV_READY,
    "publisher_ingest_and_push_ms": $T_PUBLISH,
    "consumer_transfer_tickets_decrypt_ms": $T_CONSUME,
    "block_mine_and_onchain_settlement_ms": $T_SETTLE
  },
  "totals_ms": {
    "offchain_p2p_protocol_ms": $T_OFFCHAIN,
    "onchain_anvil_deploy_plus_settle_ms": $T_ONCHAIN,
    "total_runtime_excluding_build_ms": $T_WORKFLOW
  },
  "timestamp_utc": "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
}
EOF

echo "======================================================================"
cat "$OUT_JSON"
echo "======================================================================"
