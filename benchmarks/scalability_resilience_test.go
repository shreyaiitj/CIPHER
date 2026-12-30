package benchmarks

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"math/big"
	"testing"
	"time"

	availabilitytypes "cipher/availability/availability-contracts/types"
	"cipher/availability/availability-contracts/verification"
	"cipher/integration/availability"
	"cipher/network/content/manifest"
	"cipher/network/payments"
	"cipher/network/protocol/chunk"
	"cipher/network/transfer/manager"
	"cipher/network/transport"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

type ScalabilityResult struct {
	Category         string       `json:"category"`
	ProviderCount    int          `json:"provider_count"`
	FileSizeBytes    int          `json:"file_size_bytes"`
	ChunkSizeBytes   int          `json:"chunk_size_bytes"`
	Runs             int          `json:"runs"`
	TotalDuration    LatencyStats `json:"total_duration_ms"`
	AggregateMBs     float64      `json:"aggregate_mb_s"`
	PerProviderMBs   float64      `json:"per_provider_mb_s"`
	SuccessRate      float64      `json:"success_rate"`
}

type ResilienceResult struct {
	Scenario      string  `json:"scenario"`
	Passed        bool    `json:"passed"`
	DurationMs    float64 `json:"duration_ms"`
	Notes         string  `json:"notes"`
}

// TestBenchmark_PeerScalability runs real concurrent libp2p loopback transfers
// across 1, 2, and 4 providers using the production TransferManager + work-stealing Scheduler.
func TestBenchmark_PeerScalability(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping scalability benchmark in -short mode")
	}

	const (
		fileSize  = 1 * 1024 * 1024
		chunkSize = 32 * 1024
		runs      = 3
	)
	ctx := context.Background()
	payload := deterministicPayload(99, fileSize)
	origHash := sha256.Sum256(payload)

	var results []ScalabilityResult

	for _, numProviders := range []int{1, 2, 4} {
		// Seed source once
		seedDir := t.TempDir()
		seedEng, seedKeys := newTempEngineWithKeys(t, seedDir, chunkSize)
		m, err := seedEng.Ingest(ctx, bytes.NewReader(payload), manifest.TypeFile)
		if err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		mBytes, _ := m.Serialize()
		_ = seedEng.PutManifestBytes(ctx, m.Descriptor.ID, mBytes)
		contentKey, _ := seedKeys.Get(ctx, m.Descriptor.ID)

		var provHosts []host.Host
		var provIDs []peer.ID
		for p := 0; p < numProviders; p++ {
			ph := newLocalHost(t)
			pe := newTempEngine(t, t.TempDir(), chunkSize)
			_ = pe.PutManifestBytes(ctx, m.Descriptor.ID, mBytes)
			for _, cid := range m.ChunkIDs {
				c, err := seedEng.GetChunk(ctx, cid)
				if err != nil {
					t.Fatalf("GetChunk: %v", err)
				}
				if err := pe.PutChunk(ctx, c); err != nil {
					t.Fatalf("PutChunk: %v", err)
				}
			}
			chunk.NewStreamHandler(ph, pe)
			provHosts = append(provHosts, ph)
			provIDs = append(provIDs, ph.ID())
		}

		consHost := newLocalHost(t)
		for _, ph := range provHosts {
			if err := consHost.Connect(ctx, peer.AddrInfo{ID: ph.ID(), Addrs: ph.Addrs()}); err != nil {
				t.Fatalf("connect provider: %v", err)
			}
		}

		var durations []time.Duration
		okRuns := 0
		for r := -1; r < runs; r++ {
			consDir := t.TempDir()
			consEng, consKeys := newTempEngineWithKeys(t, consDir, chunkSize)
			_ = consKeys.Put(ctx, m.Descriptor.ID, contentKey)
			sm, err := manager.NewFileSessionManager(consDir)
			if err != nil {
				t.Fatalf("NewFileSessionManager: %v", err)
			}
			tm := manager.NewTransferManager(sm, consEng, transport.NewTransport(consHost))

			start := time.Now()
			err = tm.Download(ctx, m.Descriptor.ID, m.ChunkIDs, provIDs)
			dur := time.Since(start)
			if err != nil {
				t.Logf("providers=%d run=%d error=%v", numProviders, r, err)
				continue
			}
			var out bytes.Buffer
			if err := consEng.Reassemble(ctx, m, &out); err != nil || sha256.Sum256(out.Bytes()) != origHash {
				t.Fatalf("integrity failure: err=%v", err)
			}
			if r >= 0 {
				durations = append(durations, dur)
				okRuns++
			}
		}

		stats := computeStats(durations)
		aggMBs := (float64(fileSize) / (1024 * 1024)) / (stats.MeanMs / 1000.0)
		res := ScalabilityResult{
			Category:       "concurrent_libp2p_loopback",
			ProviderCount:  numProviders,
			FileSizeBytes:  fileSize,
			ChunkSizeBytes: chunkSize,
			Runs:           runs,
			TotalDuration:  stats,
			AggregateMBs:   aggMBs,
			PerProviderMBs: aggMBs / float64(numProviders),
			SuccessRate:    float64(okRuns) / float64(runs),
		}
		results = append(results, res)
		t.Logf("[providers=%d] mean=%.2fms p50=%.2fms p95=%.2fms agg=%.2f MB/s per_prov=%.2f MB/s success=%.1f%%",
			numProviders, stats.MeanMs, stats.P50Ms, stats.P95Ms, aggMBs, res.PerProviderMBs, res.SuccessRate*100)
	}

	writeJSONReport(t, "peer_scalability_results.json", results)
}

// TestBenchmark_Resilience verifies real CIPHER resilience paths:
// missing chunk failover across partial replicas, disconnected provider failover,
// forged EIP-712 ticket rejection, and tampered Merkle proof rejection.
func TestBenchmark_Resilience(t *testing.T) {
	ctx := context.Background()
	var results []ResilienceResult

	// 1. Missing chunks on Provider A, recovered from Provider B (partial replication).
	{
		payload := deterministicPayload(7, 256*1024)
		origHash := sha256.Sum256(payload)
		seedEng, seedKeys := newTempEngineWithKeys(t, t.TempDir(), 32*1024)
		m, _ := seedEng.Ingest(ctx, bytes.NewReader(payload), manifest.TypeFile)
		mBytes, _ := m.Serialize()
		key, _ := seedKeys.Get(ctx, m.Descriptor.ID)

		pA := newLocalHost(t)
		engA := newTempEngine(t, t.TempDir(), 32*1024)
		_ = engA.PutManifestBytes(ctx, m.Descriptor.ID, mBytes)
		// Only first half of chunks on A
		for _, cid := range m.ChunkIDs[:len(m.ChunkIDs)/2] {
			c, _ := seedEng.GetChunk(ctx, cid)
			_ = engA.PutChunk(ctx, c)
		}
		chunk.NewStreamHandler(pA, engA)

		pB := newLocalHost(t)
		engB := newTempEngine(t, t.TempDir(), 32*1024)
		_ = engB.PutManifestBytes(ctx, m.Descriptor.ID, mBytes)
		// Second half on B
		for _, cid := range m.ChunkIDs[len(m.ChunkIDs)/2:] {
			c, _ := seedEng.GetChunk(ctx, cid)
			_ = engB.PutChunk(ctx, c)
		}
		chunk.NewStreamHandler(pB, engB)

		cons := newLocalHost(t)
		_ = cons.Connect(ctx, peer.AddrInfo{ID: pA.ID(), Addrs: pA.Addrs()})
		_ = cons.Connect(ctx, peer.AddrInfo{ID: pB.ID(), Addrs: pB.Addrs()})

		consDir := t.TempDir()
		consEng, consKeys := newTempEngineWithKeys(t, consDir, 32*1024)
		_ = consKeys.Put(ctx, m.Descriptor.ID, key)
		sm, _ := manager.NewFileSessionManager(consDir)
		tm := manager.NewTransferManager(sm, consEng, transport.NewTransport(cons))

		start := time.Now()
		err := tm.Download(ctx, m.Descriptor.ID, m.ChunkIDs, []peer.ID{pA.ID(), pB.ID()})
		dur := time.Since(start)
		var out bytes.Buffer
		ok := err == nil && consEng.Reassemble(ctx, m, &out) == nil && sha256.Sum256(out.Bytes()) == origHash
		results = append(results, ResilienceResult{
			Scenario:   "partial_replica_missing_chunks_failover",
			Passed:     ok,
			DurationMs: float64(dur) / float64(time.Millisecond),
			Notes:      "50/50 split across 2 providers; scheduler requeues ErrRemoteChunkNotFound misses",
		})
	}

	// 2. Provider disconnect (dead host in candidate list) with healthy fallback provider.
	{
		payload := deterministicPayload(11, 256*1024)
		origHash := sha256.Sum256(payload)
		seedEng, seedKeys := newTempEngineWithKeys(t, t.TempDir(), 32*1024)
		m, _ := seedEng.Ingest(ctx, bytes.NewReader(payload), manifest.TypeFile)
		mBytes, _ := m.Serialize()
		key, _ := seedKeys.Get(ctx, m.Descriptor.ID)

		deadHost := newLocalHost(t)
		deadID := deadHost.ID()
		_ = deadHost.Close()

		liveHost := newLocalHost(t)
		liveEng := newTempEngine(t, t.TempDir(), 32*1024)
		_ = liveEng.PutManifestBytes(ctx, m.Descriptor.ID, mBytes)
		for _, cid := range m.ChunkIDs {
			c, _ := seedEng.GetChunk(ctx, cid)
			_ = liveEng.PutChunk(ctx, c)
		}
		chunk.NewStreamHandler(liveHost, liveEng)

		cons := newLocalHost(t)
		_ = cons.Connect(ctx, peer.AddrInfo{ID: liveHost.ID(), Addrs: liveHost.Addrs()})

		consDir := t.TempDir()
		consEng, consKeys := newTempEngineWithKeys(t, consDir, 32*1024)
		_ = consKeys.Put(ctx, m.Descriptor.ID, key)
		sm, _ := manager.NewFileSessionManager(consDir)
		tm := manager.NewTransferManager(sm, consEng, transport.NewTransport(cons))

		start := time.Now()
		err := tm.Download(ctx, m.Descriptor.ID, m.ChunkIDs, []peer.ID{deadID, liveHost.ID()})
		dur := time.Since(start)
		var out bytes.Buffer
		ok := err == nil && consEng.Reassemble(ctx, m, &out) == nil && sha256.Sum256(out.Bytes()) == origHash
		results = append(results, ResilienceResult{
			Scenario:   "provider_disconnected_failover",
			Passed:     ok,
			DurationMs: float64(dur) / float64(time.Millisecond),
			Notes:      "First candidate closed before transfer; healthy second provider completes full file",
		})
	}

	// 3. Forged EIP-712 ticket rejection.
	{
		start := time.Now()
		privKey, _ := crypto.ToECDSA(crypto.Keccak256([]byte("cipher-resilience-seed")))
		signer := payments.NewTicketSigner(privKey, big.NewInt(31337), common.HexToAddress("0x000000000000000000000000000000000000CAFE"))
		ticket := payments.RoundTicket{
			Sender:      signer.Address,
			Recipient:   common.HexToAddress("0x000000000000000000000000000000000000BEEF"),
			RoundID:     big.NewInt(1),
			LocalIndex:  big.NewInt(0),
			FaceValue:   big.NewInt(1000),
			WinProb:     big.NewInt(100),
			SenderNonce: big.NewInt(1),
		}
		sig, _ := signer.SignTicket(ticket)
		sig[10] ^= 0xFF
		rejected := !signer.Verify(ticket, sig, signer.Address)
		results = append(results, ResilienceResult{
			Scenario:   "forged_eip712_ticket_rejection",
			Passed:     rejected,
			DurationMs: float64(time.Since(start)) / float64(time.Millisecond),
			Notes:      "Bit-flipped signature rejected by TicketSigner.Verify",
		})
	}

	// 4. Tampered Merkle proof rejection.
	{
		start := time.Now()
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		chunks := deterministicChunks(55, 16, 32*1024)
		tree, _ := availability.BuildMerkleTreeFromChunks(chunks)
		proof, _ := tree.GenerateProof(3)
		single, _ := availability.BuildMerkleTreeFromChunks([][]byte{chunks[3]})
		badHash := single.Root()
		badHash[0] ^= 0x01
		nonce := make([]byte, 32)
		_, _ = rand.Read(nonce)
		ch := availabilitytypes.Challenge{
			ChallengeID: "res-ch-1", ContractID: "res-c-1", ProviderID: "p1", FileID: "f1",
			ChunkID: 3, Nonce: nonce, CreatedAt: time.Now().UTC(),
		}
		sig := ed25519.Sign(priv, verification.ComputeProofDigest(badHash, nonce, ch.ChallengeID))
		resp := verification.ChallengeResponse{
			ChallengeID: ch.ChallengeID, ContractID: ch.ContractID, ProviderID: ch.ProviderID,
			FileID: ch.FileID, ChunkID: 3, ChunkHash: badHash, MerkleProof: proof,
			Signature: sig, RespondedAt: ch.CreatedAt,
		}
		ok, _ := verification.VerifyChallengeResponse(ch, resp, tree.Root(), pub, 5*time.Second)
		results = append(results, ResilienceResult{
			Scenario:   "tampered_merkle_proof_rejection",
			Passed:     !ok,
			DurationMs: float64(time.Since(start)) / float64(time.Millisecond),
			Notes:      "1-bit tampered chunk hash rejected by VerifyChallengeResponse",
		})
	}

	for _, r := range results {
		t.Logf("[%s] passed=%v dur=%.3fms (%s)", r.Scenario, r.Passed, r.DurationMs, r.Notes)
		if !r.Passed {
			t.Errorf("resilience scenario failed: %s", r.Scenario)
		}
	}
	writeJSONReport(t, "resilience_results.json", results)
}
