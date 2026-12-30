# CIPHER Benchmarking Suite

Reproducible microbenchmarks, loopback integration benchmarks, and live Anvil end-to-end timing scripts for CIPHER.

## Structure

```text
benchmarks/
├── crypto_bench_test.go          # EIP-712 sign/verify/recover, JSON ticket serde, Hashcash PoW
├── merkle_bench_test.go          # Merkle tree build (4..1024 chunks), proof gen/verify, ChallengeResponse
├── transfer_bench_test.go        # Loopback libp2p TCP chunk transfer (local vs network separated)
├── scalability_resilience_test.go# 1/2/4-provider concurrent swarming + resilience tests
├── scripts/
│   ├── run_benchmarks.ps1        # PowerShell runner for Go micro + integration benchmarks
│   └── run_e2e_anvil.sh          # Bash runner for live Anvil EVM end-to-end workflow timing
├── results/                      # Raw go test -bench outputs & JSON measurements
└── reports/
    └── SUMMARY.md                # Full methodology, environment, tables & limitations
```

## How to Run

### Windows PowerShell (Go Micro + Integration Benchmarks)
```powershell
.\benchmarks\scripts\run_benchmarks.ps1
```

Or run individually:
```powershell
# Microbenchmarks (EIP-712, ticket serde, Hashcash PoW, Merkle, challenge verification)
go test "-run=^$" "-bench=." -benchmem -benchtime=500ms -count=3 ./benchmarks

# Existing repo microbenchmarks (ChaCha20-Poly1305 & SHA-256)
go test "-run=^$" "-bench=." -benchmem -benchtime=500ms -count=3 ./network/content/crypto ./network/content/verifier

# Integration benchmarks (chunk transfer, 1/2/4-provider scalability, resilience)
go test -v -count=1 -timeout 5m ./benchmarks -run "^TestBenchmark_"

# Race detector check
go test -race -count=1 ./benchmarks -run "^TestBenchmark_Resilience$"
```

### Live Anvil End-to-End Payment Workflow (Git Bash / WSL2 / Linux / macOS)
```bash
# Stage-timed E2E benchmark (sets MSYS_NO_PATHCONV=1 on Git Bash for multiaddrs)
./benchmarks/scripts/run_e2e_anvil_bench.sh
```
