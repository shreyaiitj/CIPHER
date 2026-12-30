# CIPHER Benchmark Summary Report

**Methodology:** Warm-up iterations excluded from integration measurements; Go `testing.B` with `-benchmem -benchtime=500ms -count=3` for microbenchmarks; deterministic PRNG seeds for payloads and keys; raw outputs saved in `benchmarks/results/`.

---

## 1. Hardware & Software Environment

| Property | Value |
| :--- | :--- |
| **CPU** | `13th Gen Intel(R) Core(TM) i7-13620H` (16 logical processors) |
| **OS / Arch** | `windows/amd64` |
| **Go Version** | `go1.26.3` (module targets `go 1.25.7`) |
| **Foundry (`forge`/`anvil`/`cast`)** | `1.10.1` |

---

## 2. Microbenchmark Results (`go test -bench -benchmem -benchtime=500ms -count=3`)

Raw outputs: `benchmarks/results/cipher_microbenchmarks_raw.txt`, `benchmarks/results/microbenchmarks_raw.txt`.

| Benchmark | Config | Iter Range (`count=3`) | Time / Op (3 runs) | Throughput | Bytes / Op | Allocs / Op |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `BenchmarkChaCha20Encryptor` *(existing)* | 256 KiB chunk | 1,119 – 1,255 | 476.8 – 487.3 µs | **538.0 – 549.7 MB/s** | 270,416 B | 4 |
| `BenchmarkSHA256Digest` *(existing)* | 256 KiB chunk | 1,806 – 2,868 | 226.4 – 322.4 µs | **813.1 – 1,157.7 MB/s** | 0 B | 0 |
| `BenchmarkEIP712_SignTicket` | `RoundTicket` | 3,519 – 3,686 | 162.4 – 168.2 µs | ~6,000 sig/s | 1,076 B | 17 |
| `BenchmarkEIP712_VerifyTicket` | `RoundTicket` | 2,074 – 2,332 | 262.5 – 273.6 µs | ~3,700 verify/s | 1,312 B | 21 |
| `BenchmarkEIP712_RecoverSigner` | `RoundTicket` | 2,113 – 2,290 | 264.6 – 354.4 µs | ~2,800–3,800 rec/s | 1,312 B | 21 |
| `BenchmarkTicket_Serialize` | `chunk.BuildTicket` (JSON) | 113,824 – 148,843 | 4.30 – 4.90 µs | 65.2 – 74.1 MB/s | 481 B | 9 |
| `BenchmarkTicket_Deserialize` | `chunk.ParseTicket` (JSON) | 46,471 – 49,863 | 11.14 – 21.49 µs | 14.8 – 28.6 MB/s | 888 B | 22 |
| `BenchmarkHashcashPoW_Verify` | Difficulty 2 | 391,329 – 617,451 | 1.25 – 2.53 µs | ~395k–800k/s | 283 B | 6 |
| `BenchmarkHashcashPoW_Verify` | Difficulty 3 | 443,304 – 618,945 | 1.14 – 1.43 µs | ~697k–876k/s | 284 B | 6 |
| `BenchmarkHashcashPoW_Generate` | Difficulty 2 | 657 – 786 | 761.4 – 1,392.4 µs | ~718–1,313/s | 227,659 B | 4,730 |
| `BenchmarkMerkle_BuildTree` | 4 × 32 KiB (128 KiB) | 4,177 – 4,550 | 131.6 – 143.1 µs | 915.7 – 995.9 MB/s | 888 B | 20 |
| `BenchmarkMerkle_BuildTree` | 64 × 32 KiB (2 MiB) | 265 – 273 | 2.28 – 2.36 ms | 889.2 – 918.3 MB/s | 13,144 B | 219 |
| `BenchmarkMerkle_BuildTree` | 256 × 32 KiB (8 MiB) | 56 – 79 | 8.60 – 10.22 ms | 821.0 – 975.3 MB/s | 52,392 B | 811 |
| `BenchmarkMerkle_BuildTree` | 1,024 × 32 KiB (32 MiB) | 16 – 18 | 30.76 – 35.13 ms | 955.2 – 1,090.9 MB/s | 215,416 B | 3,134 |
| `BenchmarkMerkle_GenerateProof` | 4 / 64 / 256 / 1,024 chunks | 131k – 1.55M | 0.60 – 5.14 µs | — | 112 – 1,040 B | 3 – 14 |
| `BenchmarkMerkle_VerifyProof` | 4 chunks | 1.00M – 1.08M | **0.54 – 0.56 µs** | — | 64 B | 2 |
| `BenchmarkMerkle_VerifyProof` | 64 chunks | 377k – 404k | **1.65 – 1.81 µs** | — | 192 B | 6 |
| `BenchmarkMerkle_VerifyProof` | 256 chunks | 232k – 279k | **2.19 – 2.88 µs** | — | 256 B | 8 |
| `BenchmarkMerkle_VerifyProof` | 1,024 chunks | 200k – 219k | **2.71 – 2.85 µs** | — | 320 B | 10 |
| `BenchmarkAvailability_ChallengeResponseVerify` | 64 × 32 KiB, Merkle + Ed25519 + deadline | 3,068 – 3,127 | **190.9 – 217.4 µs** | ~4,600–5,200/s | 224 B | 7 |

---

## 3. Integration Benchmarks — Real Loopback libp2p TCP

Raw outputs: `benchmarks/results/chunk_transfer_results.json`, `benchmarks/results/peer_scalability_results.json`, `benchmarks/results/resilience_results.json`.

### A. Single-Provider Chunk Transfer (`TestBenchmark_ChunkTransfer`, 5 measured runs + 1 warm-up)

| File Size | Chunk Size | Chunks | Local Ingest | Local Reassemble | Transfer Mean (± Std) | Transfer p50 / p95 | Per-Chunk p50 / p95 / p99 | Throughput | Success |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 128 KiB | 32 KiB | 4 | 36.96 ms | 49.70 ms | 47.67 ± 4.38 ms | 46.90 / 55.00 ms | **11.18 / 14.40 / 16.73 ms** | 2.62 MB/s | **100%** |
| 1 MiB | 32 KiB | 32 | 429.29 ms | 1,576.69 ms | 2,637.17 ± 2,350.73 ms | 1,284.38 / 5,721.69 ms | 28.96 / 289.63 / 511.12 ms | 0.38 MB/s | **100%** |
| 4 MiB | 256 KiB | 16 | 2,811.95 ms | — *(see JSON)* | 1,921.23 ms | 1,773.15 / 3,601.48 ms | 76.20 / 380.44 ms | 2.08 MB/s | **100%** |

*Why is `1 MiB / 32 KiB` slower and higher variance than `4 MiB / 256 KiB`?* Every chunk written to `FSStorage` executes an atomic temp-file + **`fsync` + `os.Rename`** on Windows NTFS. Larger chunks amortize per-chunk filesystem metadata & `fsync` overhead significantly (and note OneDrive-synced parent directories or Defender scanning can amplify NTFS latency spikes on local Windows runs).

### B. Concurrent Peer Scalability (`TestBenchmark_PeerScalability`, 1 MiB / 32 KiB chunks, 3 measured runs + 1 warm-up)

| Providers | Mean Total Time (± Std) | p50 / p95 | Aggregate Throughput | Per-Provider Throughput | Success |
| :--- | :--- | :--- | :--- | :--- | :--- |
| 1 | 667.66 ± 230.19 ms | 525.25 / 992.38 ms | 1.50 MB/s | 1.50 MB/s | **100%** |
| 2 | 672.29 ± 156.83 ms | 591.08 / 891.63 ms | 1.49 MB/s | 0.74 MB/s | **100%** |
| 4 | **504.61 ± 67.87 ms** | 516.82 / 580.96 ms | **1.98 MB/s** | 0.50 MB/s | **100%** |

Moving from 1 → 4 concurrent providers reduced mean transfer time by **24.4%** and cut standard deviation by **70.5%** (from 230.19 ms to 67.87 ms), even on a single loopback host sharing one SSD `fsync` queue.

### C. Resilience Scenarios (`TestBenchmark_Resilience`)

| Scenario | Passed | Duration | Behavior Verified |
| :--- | :--- | :--- | :--- |
| `partial_replica_missing_chunks_failover` | **PASS** | 174.22 ms | 50/50 split across 2 providers; scheduler requeues `ErrRemoteChunkNotFound` misses |
| `provider_disconnected_failover` | **PASS** | 300.22 ms | First provider closed pre-transfer; healthy second provider completes full file |
| `forged_eip712_ticket_rejection` | **PASS** | 0.59 ms | 1-bit flipped signature rejected by `TicketSigner.Verify` |
| `tampered_merkle_proof_rejection` | **PASS** | 3.51 ms | 1-bit tampered chunk hash rejected by `VerifyChallengeResponse` |

---

## 4. End-to-End Local Anvil Workflow (`run_e2e_anvil_bench.sh`)

Executed against live local Anvil (`chain_id: 31337`) using compiled `provider`, `publisher`, and `consumer` binaries, a **128 KiB** payload (`4 × 32 KiB` chunks), and **4/4** EIP-712 payment tickets verified on the provider, followed by `Step2_Settle.s.sol` on-chain settlement. Raw output: `benchmarks/results/e2e_anvil_timing.json`.

| Stage | Measured Time |
| :--- | :--- |
| Binary compilation (`build_binaries_ms_excluded`) | 82,788 ms *(excluded from runtime)* |
| Anvil EVM startup | 7,750 ms |
| Contract deploy & setup (`Step1_Setup.s.sol`) | 8,170 ms |
| Provider daemon startup & ready | 5,457 ms |
| Publisher ingest & push (`128 KiB`, `/cipher/push/1.0.0`) | 6,998 ms |
| Consumer download + 4 EIP-712 tickets + decrypt + SHA-256 verify | 4,676 ms |
| Mine 20 blocks & on-chain settlement (`Step2_Settle.s.sol`) | 3,496 ms |
| **Off-chain P2P total (publish + consume)** | **11,674 ms** |
| **On-chain Anvil total (deploy + settle)** | **11,666 ms** |
| **Total E2E runtime (excluding build)** | **36,547 ms** |

- **Integrity & Ticket Verification:** `sha256_match = true`, `verified_tickets = 4 / 4`.
- **Re-run Command (Git Bash):** `PATH="$USERPROFILE/.foundry/bin:$PATH" ./benchmarks/scripts/run_e2e_anvil_bench.sh`

---

## 5. Limitations & Measurement Bias

1. **Loopback TCP & Shared Disk:** Integration benchmarks measure single-host loopback libp2p + shared NTFS SSD (`fsync` contention). Results do **not** represent multi-region WAN throughput or production-scale cluster capacity.
2. **No Kernel Packet Loss:** `tc netem` was not run on Windows; resilience tests validate logical failover and cryptographic rejection instead of simulated packet loss.
3. **Small Sample Size on Integration Runs:** 3–5 runs per integration config; variance on `1 MiB / 32 KiB` reflects Windows filesystem jitter (`fsync` / background scanning).
4. **Local Anvil EVM vs. Public Testnet/Mainnet:** Stage 4's Anvil timings reflect single-host local JSON-RPC (`anvil_mine 20` instant mining) rather than real L1/L2 block times and mempool propagation.
