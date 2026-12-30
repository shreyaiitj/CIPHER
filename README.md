# CIPHER — Trust-Minimized Decentralized Content Delivery Network

> **A full-stack decentralized CDN built with Go, libp2p, Solidity, and EVM smart contracts.**  
> Publishers encrypt and content-address data with Merkle commitments, permissionless providers cache and serve it over Kademlia DHT & Circuit Relay v2, and consumers swarm-download chunks using zero-gas EIP-712 probabilistic micropayments with batched on-chain settlement, availability challenges, and collateral slashing.

![Go](https://img.shields.io/badge/Go-1.25.7-00ADD8?logo=go&logoColor=white)
![Solidity](https://img.shields.io/badge/Solidity-Foundry%20%26%20Hardhat-363636?logo=solidity&logoColor=white)
![libp2p](https://img.shields.io/badge/Networking-libp2p%20%7C%20DHT%20%7C%20QUIC-26B48F)

CIPHER is designed for **verifiable content delivery and caching**, not permanent decentralized storage.

---

## Why CIPHER?

Centralized CDNs (Cloudflare, Fastly, CloudFront) concentrate control, censorship capability, and single points of failure. **CIPHER** replaces corporate intermediaries with cryptographic guarantees and game-theoretic economic incentives:

1. **Decoupled Capabilities** — Content descriptions (immutable manifests) are decoupled from decryption rights (content keys).
2. **Encrypted Content-Addressing** — Files are chunked and encrypted independently with **XChaCha20-Poly1305**; chunks are addressed strictly by the **SHA-256** digest of their ciphertext.
3. **Strict 3-Plane Separation**:
   - **Control Plane** — Kademlia DHT for routing & provider discovery (`CID → Provider PeerIDs`), Circuit Relay v2 + DCUtR hole-punching for NAT traversal.
   - **Data Plane** — High-throughput chunk streaming (`/cipher/chunk/1.0.0`), circular-stride multi-provider replication (`/cipher/push/1.0.0`), and live availability challenge/voucher streams (`/cipher/availability/1.0.0`).
   - **Economic & Availability Plane** — Zero-gas off-chain **EIP-712** probabilistic micropayments (`MsgTicket 0x07`) with batched commit-reveal lottery settlement, optimistic availability vouchers, Hashcash PoW anti-spam, and proportional collateral slashing.
4. **Stateless Providers & Client-Side Swarming** — Work-stealing schedulers, parallel chunk fetches, retries, and out-of-order decryption live entirely on the client.
5. **Dual Identity Architecture** — Isolated **Ed25519** keys for libp2p peer identity paired with **Secp256k1** keys (`0600`-guarded) for EVM payment authorization and settlement.

---

## System Architecture

```mermaid
flowchart LR
    subgraph Control["CONTROL PLANE"]
        DHT["Kademlia DHT"]
        Relay["Circuit Relay v2 + DCUtR"]
    end

    subgraph Data["DATA PLANE (Go / libp2p)"]
        Pub["Publisher\n(XChaCha20 + Merkle)"]
        Prov["Provider\n(Stateless CAS Store)"]
        Cons["Consumer\n(Work-Stealing Swarm)"]
        Pub -->|"/cipher/push/1.0.0"| Prov
        Pub <-->|"/cipher/availability/1.0.0\n(Challenges, Proofs, Vouchers)"| Prov
        Prov -->|"/cipher/chunk/1.0.0"| Cons
        Cons -.->|"MsgTicket 0x07\n(EIP-712 Off-Chain)"| Prov
    end

    subgraph Settlement["ECONOMIC & AVAILABILITY PLANE (Solidity / Go)"]
        PC["PaymentChannel.sol\n(Unidirectional Escrow)"]
        SE["SettlementEngine.sol\n(Batched Raffle Payouts)"]
        CR["CommitRevealEntropy.sol\n(Round Randomness)"]
        DR["ChunkDisputeResolver\n& ProviderRegistry"]
        ES["EscrowContract.sol\n(Collateral & Slashing)"]
        POR["Proof-of-Request\n(Hashcash PoW & Replicas)"]
    end

    Pub & Prov --> DHT
    Cons --> DHT
    Prov & Cons -.-> Relay
    Prov -->|"commitRoundSecret &\nclaimTicket"| SE
    SE --> PC
    SE --> CR
    SE --> DR
    Cons -->|"openChannel"| PC
    Pub -->|"recordFailure / settle"| ES
    Prov --> POR
```

### Protocol Roles

- **Publisher** (`nodes/publisher`) — Chunks and encrypts raw content (`XChaCha20-Poly1305`), builds SHA-256 Merkle commitments, pushes replicas (`R >= 2`) via `/cipher/push/1.0.0`, and issues availability challenges & optimistic `PaymentState` vouchers over `/cipher/availability/1.0.0`.
- **Provider** (`nodes/provider`) — Permissionless node hosting content-addressed storage (`FSStore`), announcing CIDs to Kademlia DHT, validating incoming requests (Hashcash PoW + Ed25519 signatures), verifying streaming `MsgTicket`s, serving chunks, and claiming batched on-chain payouts.
- **Consumer** (`nodes/consumer`) — Discovers providers via DHT, swarm-downloads chunks concurrently via a work-stealing scheduler, verifies SHA-256 ciphertext digests and Merkle proofs, streams EIP-712 micropayment tickets, and decrypts/reassembles plaintext.

---

## Development Domains & Deep Dive

CIPHER is decomposed into **three independently owned domains** plus a cross-domain integration layer:

### 1. Network Plane ([`network/`](network/))
- **Transport & NAT Traversal** (`transport/`, `cmd/bootstrap`, `cmd/relay`, `cmd/dht_inspect`): Multi-transport libp2p host (TCP, WebSockets, QUIC) with Circuit Relay v2 reservations, `EnableNATService()`, and background DCUtR hole-punching.
- **Content Engine** (`content/`): Fixed-size chunking (32 KiB default), 2-level hex-sharded atomic CAS storage (`FSStorage` with `fsync` + `rename`), ChaCha20-Poly1305 AEAD with deterministic index-bound nonces (`SHA-256("cipher-nonce" || index)[:12]`), and SHA-256 ciphertext digests.
- **Distribution & Swarming** (`distribution/`, `transfer/`, `retrieval/`): Circular-stride multi-provider replication (`GlobalReplicaTracker` + failover rounds) and a client-side work-stealing scheduler with atomic JSON pause/resume (`FileSessionManager`).
- **Wire Protocols** (`protocol/chunk`, `protocol/push`): Hardened length-prefixed framing for `/cipher/chunk/1.0.0` (with synchronous `MsgTicket 0x07` verification) and `/cipher/push/1.0.0` (allowlist/open policy + DHT auto-announcement).
- **Dual Identity & Go Bindings** (`identity/`, `payments/`): Ed25519 (libp2p) + Secp256k1 (EVM) key management, EIP-712 `RoundTicket` signer, and `abigen` contract clients.

### 2. Availability & Proof-of-Request Plane ([`availability/`](availability/) & [`integration/availability/`](integration/availability/))
- **Availability Contracts** (`availability-contracts/`): State-machine lifecycle (`PROPOSED → AGREED → TRANSFERRING → READY → ACTIVE → COMPLETED/EXPIRED/TERMINATED/DISPUTED`), epoch-based sampling without replacement + 1/3 probabilistic round termination, binary SHA-256 Merkle proof verification (deadline & replay-guarded), and deterministic integer-rounded proportional settlement.
- **Proof-of-Request** (`proof-of-request/`): Ed25519-signed `CacheAnnouncement`s, multi-provider `Replica` tracking (`R >= 2`), active-window demand tracking, and **Hashcash PoW** (SHA-256 leading-zero difficulty) request validation.
- **Optimistic Escrow & Slashing** (`escrow-payment/` + `EscrowContract.sol`): Dual-identity binding (`peerID ↔ providerEthAddr`), monotonic off-chain cumulative `PaymentState` vouchers (EIP-191 / Ed25519), `AvailabilityPaymentDispatcher` (resetting failure streaks on `PASS` and bundling `K = 3` signed `FailRecord`s as `SlashEvidence` on `FAIL`), and on-chain `EscrowContract.sol` (`submitPaymentState`, `settleContract`, `markFailure`, `disputeFailure`, `slashCollateral`).
- **Wire Integration** (`integration/availability/`): `CoordinatorBridge`, `ProviderProofEngine` (lazy/eager Merkle tree builder), `StorageChunkCountResolver`, and `DemandAndReplicaManager` over `/cipher/availability/1.0.0` (`0x20–0x23`).

### 3. Payments & Economic Settlement Plane ([`payments/`](payments/))
Executing an on-chain transaction per 32 KiB chunk is economically prohibitive on EVM chains. CIPHER replaces per-chunk transactions with **Unidirectional Payment Channels** and **Probabilistic Micropayments**, reducing on-chain settlement overhead from **O(N) to O(1) transactions per round**:
- **`PaymentChannel.sol`**: Unidirectional consumer-to-provider ETH escrow with timelocked `CHANNEL_UNLOCK_PERIOD` (`7200` blocks) withdrawals and authorized engine payouts.
- **`SettlementEngine.sol`**: Round lifecycle (`commitRoundSecret` → `settleRound` / `settleRoundBatch`), replay nullifiers (`usedTickets`, `usedFallbackTickets`), and `PartialFallback` mode (`markRoundPartial` + `claimFallbackTicket`) if a channel unlocks or a round goes stale (`ROUND_STALE_TIMEOUT = 3600`).
- **`CommitRevealEntropy.sol` & `RaffleMath.sol`**: Unbiasable commit-reveal + `blockhash(commitBlock + CONFIRMATION_DELAY)` (`15` blocks) entropy for EIP-712 `RoundTicket` draws and double-hashed Merkle dispute proofs.
- **`ChunkDisputeResolver.sol`**: On-chain chunk delivery arbitration within `DISPUTE_RESPONSE_WINDOW` (`1200` blocks); unresolved disputes void the round and trigger **20% stake slashing** (`SLASH_BPS = 2000`).
- **`ProviderRegistry.sol` & `ProtocolConfig.sol`**: Staked provider registration (`MIN_PROVIDER_STAKE = 1 ether`), `UNBONDING_PERIOD` (`7200` blocks), and `MAX_ROUND_SIZE` (`10,000`).

---

## Repository layout

```text
CIPHER/
├── docs/                   Protocol and architecture documentation
├── network/                Decentralized CDN networking & payment bindings
│   ├── cmd/                Network services (bootstrap, relay, peer)
│   ├── content/            Chunking, CAS storage, encryption, Merkle verification
│   ├── discovery/          Kademlia DHT routing & provider discovery
│   ├── distribution/       Multi-provider replication engine (circular stride)
│   ├── identity/           Ed25519 (P2P) and Secp256k1 (Ethereum) key management
│   ├── payments/           Go contract bindings (abigen), EIP-712 signer, and client
│   ├── protocol/           Wire protocols (/cipher/chunk/1.0.0 + MsgTicket, /cipher/push/1.0.0)
│   ├── transfer/           Worker pool, transfer sessions, work-stealing scheduler
│   └── transport/          libp2p host, stream, and circuit v2 relay management
├── availability/           Availability mechanisms
│   └── contracts/          Availability-specific smart contracts
├── payments/               Economic settlement & smart contracts
│   ├── src/                Payment, escrow, lottery entropy, and settlement contracts
│   ├── script/             Deployment, setup, and settlement scripts
│   └── test/               Foundry Forge test suites
├── shared/                 Stable shared definitions and utilities
├── nodes/                  Publisher, provider, and consumer applications
│   ├── publisher/          Content ingestion and remote push distributor
│   ├── provider/           Decentralized storage node & chunk server
│   └── consumer/           Content discovery, swarming download & reassembly
├── integration/            Cross-domain composition and adapters
├── tests/                  Cross-module and end-to-end tests
│   ├── e2e/                Automated integration & lifecycle test scripts
│   └── robustness/         Fuzzing & boundary verification tests
├── scripts/                Development and operational utilities
├── config/                 Shared configuration templates
└── docker/                 Optional local container environment
```

## Quick Start

> [!IMPORTANT]
> **Notice for Local Testing:**
> Local multi-terminal testing, role simulations, and verification suites must be executed against the **`local`** branch of the repository:
> 👉 **[https://github.com/devlup-labs/CIPHER/tree/local](https://github.com/devlup-labs/CIPHER/tree/local)**
>
> ```bash
> git clone https://github.com/devlup-labs/CIPHER.git
> cd CIPHER
> git checkout local
> ```

### 1. Build Binaries
```bash
# Build all nodes and network services
go build -o bin/publisher ./nodes/publisher
go build -o bin/provider ./nodes/provider
go build -o bin/consumer ./nodes/consumer
go build -o bin/bootstrap ./network/cmd/bootstrap
go build -o bin/relay ./network/cmd/relay
```

## 🧪 Testing Locally

> [!IMPORTANT]
> **Notice for Local Testing:**
> All local multi-terminal testing, role simulations, and verification suites must be executed against the **`local`** branch of the repository:
> 👉 **[https://github.com/devlup-labs/CIPHER/tree/local](https://github.com/devlup-labs/CIPHER/tree/local)**
>
> ```bash
> git clone https://github.com/devlup-labs/CIPHER.git
> cd CIPHER
> git checkout local
> ```

### Dedicated Platform Testing Guides
Detailed installation instructions, system permissions, external dependencies, and OS-specific run commands:

| Platform | Guide | Recommended Environment |
| :--- | :--- | :--- |
| **Unified** | [`docs/testing/general.md`](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/general.md) | Architecture, verification topology, global prerequisites & tools |
| **Windows** | [`docs/testing/windows.md`](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/windows.md) | WSL2 (Ubuntu 22.04/24.04 LTS) or Git Bash with native Foundry |
| **Linux** | [`docs/testing/linux.md`](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/linux.md) | Ubuntu / Debian / Fedora / Arch Linux (native POSIX background orchestration) |
| **macOS** | [`docs/testing/mac.md`](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/mac.md) | Apple Silicon & Intel (10-window desktop perimeter tiling or single-terminal) |

---

### Local Test Execution Modes

```bash
# 1. Complete 13-Checkpoint Architecture Orchestrator (10 Specialized Node Roles)
./local_multiple_terminal_test.sh --auto            # Option 1: macOS 10-window desktop tiled layout (Automated non-stop)
./local_multiple_terminal_test.sh                  # Option 2: macOS 10-window desktop tiled layout (Interactive step-by-step)
./local_multiple_terminal_test.sh --single --auto   # Option 3: Universal single-terminal mode (Automated non-stop CI - Linux, macOS, WSL2)
./local_multiple_terminal_test.sh --single          # Option 4: Universal single-terminal mode (Interactive step-by-step)

# 2. Master Verification Pipeline (Solidity + Unit + Adversarial Wire + Live Anvil Settlement)
./test_workflow.sh

# 3. Smart Contract Verification (Foundry Forge)
(cd payments && forge test)                                 # Payments, escrow, and EIP-712 settlement (46 tests)
(cd availability/escrow-payment/escrow && forge test)       # Availability escrow and slashing contracts (7 tests)

# 4. Go Unit, Cryptography & Adversarial Wire Protocol Suites
go test ./network/...                                       # Full network unit test suite
go test -v ./network/protocol/chunk -run TestChunkProtocol  # Adversarial wire streaming & ticket forge rejection

# 5. Cross-Domain End-to-End System Integration Tests
./tests/e2e/payment_transfer_anvil_e2e.sh                   # Live Anvil EVM P2P chunk transfer & settlement
./tests/e2e/remote_push_e2e.sh                              # Remote push & replication (R=2, dead-node kill)
./tests/e2e/roles_e2e.sh                                    # Role-based DHT provider discovery & swarm retrieval
./tests/e2e/provider_lifecycle_e2e.sh                       # Standalone provider crash-recovery & persistence
./scripts/run_simulation.sh                                 # Multi-epoch availability, demand spikes & slashing simulation
```

---

## 🚀 Running Nodes in Staging / Production

```bash
# 1. Start DHT Bootstrap Node
./bin/bootstrap -p 4003

# 2. Start Circuit Relay v2 Node (NAT Traversal Proxy)
./bin/relay

# 3. Start Storage Provider (with EVM ticket verification & CAS storage)
./bin/provider -p 4101 -store ./p1_store -bootstrap "<BOOTSTRAP_MULTIADDR>" \
  --eth-rpc "http://127.0.0.1:8545" --entropy-addr "<ENTROPY_CONTRACT_ADDR>"

# 4. Ingest, Encrypt & Push Content Across Providers with Replication R=2
./bin/publisher -file ./sample.mp4 -bootstrap "<BOOTSTRAP_MULTIADDR>" -replication 2 -push

# 5. Swarm Download Content as a Consumer (streaming EIP-712 payment tickets)
./bin/consumer -fetch "<CONTENT_ID>" -key "<KEY>" -out ./downloaded.mp4 -bootstrap "<BOOTSTRAP_MULTIADDR>" \
  --eth-rpc "http://127.0.0.1:8545" --eth-key "<CLIENT_ETH_PRIVKEY>" \
  --entropy-addr "<ENTROPY_CONTRACT_ADDR>" --provider-eth-addr "<PROVIDER_ETH_ADDR>"
```

---

## 📚 Documentation & Technical References

The complete architectural specifications, protocol designs, and test logs are maintained in the [`docs/`](https://github.com/shreyaiitj/CIPHER/blob/main/docs) directory:

### Architecture & System Specifications
* 🏛️ **[System Architecture & Security Model](https://github.com/shreyaiitj/CIPHER/blob/main/docs/architecture.md)** — Core primitives, trust-minimization invariants, and domain ownership boundaries.
* 📦 **[Availability Subsystem & Proof Engine](https://github.com/shreyaiitj/CIPHER/blob/main/docs/availability_integration.md)** — Ingestion, Merkle proof trees, availability epochs, challenges, and collateral slashing.
* 💳 **[Network & Economic Settlement Integration](https://github.com/shreyaiitj/CIPHER/blob/main/docs/network_payments_integration.md)** — Dual identity (Ed25519 + Secp256k1), EIP-712 lottery tickets, and on-chain arbitration.
* 🌐 **[Circuit Relay v2 & NAT Deployment](https://github.com/shreyaiitj/CIPHER/blob/main/docs/relay_deployment.md)** — HOP protocol reservations, hole-punching proxy configuration, and production topology.
* 🗺️ **[Development Roadmap & Milestones](https://github.com/shreyaiitj/CIPHER/blob/main/docs/roadmap.md)** — Phased delivery plan and future protocol enhancements.

### Testing & Verification Guides
* 🎯 **[13-Step Local Testing & Architecture Execution Guide](https://github.com/shreyaiitj/CIPHER/blob/main/docs/13_step_local_testing_execution.md)** — Checkpoint-by-checkpoint technical breakdown with live terminal outputs, logs, and cryptographic audits.
* 🧪 **[Master Testing Strategy & Quick Start](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing.md)** — Complete test inventory, adversarial scenarios, and physical multi-laptop test setup.
* 🌐 **[General Testing Architecture & Matrix](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/general.md)** — Unified topology, prerequisite matrix, and repository-relative conventions.
* 🪟 **[Windows Testing Guide (WSL2 / Git Bash)](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/windows.md)** — WSL2 configuration, build tools, firewall permissions, and run commands.
* 🐧 **[Linux Testing Guide (Ubuntu, Fedora, Arch)](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/linux.md)** — Native Linux packages, `ulimit` tuning, non-root ports, and CI automation.
* 🍏 **[macOS Testing Guide (Apple Silicon & Intel)](https://github.com/shreyaiitj/CIPHER/blob/main/docs/testing/mac.md)** — Homebrew setup, AppleScript window tiling, automation permissions, and single-terminal fallback.
