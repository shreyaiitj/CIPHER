package benchmarks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	mrand "math/rand"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"cipher/network/content/core"
	contentcrypto "cipher/network/content/crypto"
	"cipher/network/content/engine"
	"cipher/network/content/manifest"
	"cipher/network/content/storage"
	"cipher/network/content/verifier"
	"cipher/network/protocol/chunk"
	"cipher/network/transfer/manager"
	"cipher/network/transport"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

type LatencyStats struct {
	Count  int     `json:"count"`
	MeanMs float64 `json:"mean_ms"`
	StdMs  float64 `json:"std_ms"`
	P50Ms  float64 `json:"p50_ms"`
	P95Ms  float64 `json:"p95_ms"`
	P99Ms  float64 `json:"p99_ms"`
	MinMs  float64 `json:"min_ms"`
	MaxMs  float64 `json:"max_ms"`
}

func computeStats(samples []time.Duration) LatencyStats {
	if len(samples) == 0 {
		return LatencyStats{}
	}
	ms := make([]float64, len(samples))
	var sum float64
	for i, d := range samples {
		v := float64(d) / float64(time.Millisecond)
		ms[i] = v
		sum += v
	}
	sort.Float64s(ms)
	mean := sum / float64(len(ms))
	var sq float64
	for _, v := range ms {
		diff := v - mean
		sq += diff * diff
	}
	std := math.Sqrt(sq / float64(len(ms)))
	pct := func(p float64) float64 {
		idx := int(math.Ceil(p*float64(len(ms)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(ms) {
			idx = len(ms) - 1
		}
		return ms[idx]
	}
	return LatencyStats{
		Count:  len(ms),
		MeanMs: mean,
		StdMs:  std,
		P50Ms:  pct(0.50),
		P95Ms:  pct(0.95),
		P99Ms:  pct(0.99),
		MinMs:  ms[0],
		MaxMs:  ms[len(ms)-1],
	}
}

func newLocalHost(t testing.TB) host.Host {
	t.Helper()
	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func newTempEngineWithKeys(t testing.TB, dir string, chunkSize int) (*engine.ContentEngine, *engine.LocalKeyProvider) {
	t.Helper()
	if err := storage.NewFSStorage(dir); err != nil {
		t.Fatalf("NewFSStorage: %v", err)
	}
	store := storage.NewFSStore(dir)
	kp := engine.NewLocalKeyProvider()
	cfg := core.EngineConfig{ChunkSize: uint32(chunkSize)}
	return engine.NewContentEngine(cfg, contentcrypto.NewChaCha20Encryptor(), verifier.NewSHA256Digest(), store, store, kp, store), kp
}

func newTempEngine(t testing.TB, dir string, chunkSize int) *engine.ContentEngine {
	eng, _ := newTempEngineWithKeys(t, dir, chunkSize)
	return eng
}

func deterministicPayload(seed int64, size int) []byte {
	rng := mrand.New(mrand.NewSource(seed))
	buf := make([]byte, size)
	rng.Read(buf)
	return buf
}

type TransferResult struct {
	Category         string       `json:"category"`
	FileSizeBytes    int          `json:"file_size_bytes"`
	ChunkSizeBytes   int          `json:"chunk_size_bytes"`
	ChunkCount       int          `json:"chunk_count"`
	Runs             int          `json:"runs"`
	LocalIngestMs    float64      `json:"local_ingest_ms"`
	LocalReassembleMs float64     `json:"local_reassemble_ms"`
	TransferTotal    LatencyStats `json:"transfer_total_ms"`
	PerChunkLatency  LatencyStats `json:"per_chunk_latency_ms"`
	ThroughputMBs    float64      `json:"throughput_mb_s"`
	SuccessRate      float64      `json:"success_rate"`
	RawChunkSamplesMs []float64   `json:"raw_chunk_samples_ms,omitempty"`
}

func writeJSONReport(t *testing.T, name string, v any) {
	t.Helper()
	dir := filepath.Join("results")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("warning: mkdir results: %v", err)
		return
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Logf("warning: marshal %s: %v", name, err)
		return
	}
	outPath := filepath.Join(dir, name)
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		t.Logf("warning: write %s: %v", outPath, err)
		return
	}
	t.Logf("wrote %s", outPath)
}

// TestBenchmark_ChunkTransfer measures real loopback libp2p TCP chunk transfer,
// separating local ContentEngine ingest/reassemble time from network transfer time.
func TestBenchmark_ChunkTransfer(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration benchmark in -short mode")
	}

	configs := []struct {
		fileSize  int
		chunkSize int
		runs      int
	}{
		{fileSize: 128 * 1024, chunkSize: 32 * 1024, runs: 5},   // 4 chunks (matches 4-chunk workflow)
		{fileSize: 1 * 1024 * 1024, chunkSize: 32 * 1024, runs: 5},
		{fileSize: 4 * 1024 * 1024, chunkSize: 256 * 1024, runs: 5},
	}

	var results []TransferResult
	ctx := context.Background()

	for _, cfg := range configs {
		provHost := newLocalHost(t)
		consHost := newLocalHost(t)
		if err := consHost.Connect(ctx, peer.AddrInfo{ID: provHost.ID(), Addrs: provHost.Addrs()}); err != nil {
			t.Fatalf("connect: %v", err)
		}

		provDir := t.TempDir()
		provEng, provKeys := newTempEngineWithKeys(t, provDir, cfg.chunkSize)
		chunk.NewStreamHandler(provHost, provEng)

		payload := deterministicPayload(42, cfg.fileSize)
		origHash := sha256.Sum256(payload)

		ingestStart := time.Now()
		m, err := provEng.Ingest(ctx, bytes.NewReader(payload), manifest.TypeFile)
		if err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		mBytes, err := m.Serialize()
		if err != nil {
			t.Fatalf("Serialize manifest: %v", err)
		}
		if err := provEng.PutManifestBytes(ctx, m.Descriptor.ID, mBytes); err != nil {
			t.Fatalf("PutManifestBytes: %v", err)
		}
		ingestDur := time.Since(ingestStart)

		var runDurations []time.Duration
		var chunkSamples []time.Duration
		var lastReassembleDur time.Duration
		successes := 0
		totalAttempts := 0

		// 1 warm-up run excluded from statistics.
		for run := -1; run < cfg.runs; run++ {
			consDir := t.TempDir()
			consEng, consKeys := newTempEngineWithKeys(t, consDir, cfg.chunkSize)
			// Share key out-of-band so reassembly can verify SHA-256 integrity.
			if key, err := provKeys.Get(ctx, m.Descriptor.ID); err == nil {
				_ = consKeys.Put(ctx, m.Descriptor.ID, key)
			}

			client, err := chunk.NewClient(ctx, transport.NewTransport(consHost), provHost.ID(), consEng)
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			txStart := time.Now()
			if _, err := client.Resolve(ctx, m.Descriptor.ID); err != nil {
				_ = client.Close()
				t.Fatalf("Resolve: %v", err)
			}
			runOK := true
			for _, cid := range m.ChunkIDs {
				cStart := time.Now()
				fetched, err := client.FetchChunk(ctx, cid)
				if err == nil {
					err = consEng.PutChunk(ctx, fetched)
				}
				cDur := time.Since(cStart)
				if run >= 0 {
					totalAttempts++
					if err == nil {
						successes++
						chunkSamples = append(chunkSamples, cDur)
					} else {
						runOK = false
					}
				} else if err != nil {
					runOK = false
				}
			}
			txDur := time.Since(txStart)
			_ = client.Close()

			if !runOK {
				t.Fatalf("transfer failed in run %d", run)
			}

			reStart := time.Now()
			var out bytes.Buffer
			if err := consEng.Reassemble(ctx, m, &out); err != nil {
				t.Fatalf("Reassemble: %v", err)
			}
			reDur := time.Since(reStart)
			if sha256.Sum256(out.Bytes()) != origHash {
				t.Fatalf("SHA-256 mismatch after reassembly")
			}

			if run >= 0 {
				runDurations = append(runDurations, txDur)
				lastReassembleDur = reDur
			}
		}

		totalStats := computeStats(runDurations)
		chunkStats := computeStats(chunkSamples)
		meanSec := totalStats.MeanMs / 1000.0
		mbps := (float64(cfg.fileSize) / (1024 * 1024)) / meanSec

		rawMs := make([]float64, len(chunkSamples))
		for i, d := range chunkSamples {
			rawMs[i] = float64(d) / float64(time.Millisecond)
		}

		res := TransferResult{
			Category:          "integration_loopback_tcp",
			FileSizeBytes:     cfg.fileSize,
			ChunkSizeBytes:    cfg.chunkSize,
			ChunkCount:        len(m.ChunkIDs),
			Runs:              cfg.runs,
			LocalIngestMs:     float64(ingestDur) / float64(time.Millisecond),
			LocalReassembleMs: float64(lastReassembleDur) / float64(time.Millisecond),
			TransferTotal:     totalStats,
			PerChunkLatency:   chunkStats,
			ThroughputMBs:     mbps,
			SuccessRate:       float64(successes) / float64(totalAttempts),
			RawChunkSamplesMs: rawMs,
		}
		results = append(results, res)
		t.Logf("[file=%d chunk=%d chunks=%d] ingest=%.2fms tx_mean=%.2fms (p50=%.2f p95=%.2f p99=%.2f) chunk_p50=%.3fms chunk_p95=%.3fms thr=%.2f MB/s success=%.1f%%",
			cfg.fileSize, cfg.chunkSize, len(m.ChunkIDs),
			res.LocalIngestMs, totalStats.MeanMs, totalStats.P50Ms, totalStats.P95Ms, totalStats.P99Ms,
			chunkStats.P50Ms, chunkStats.P95Ms, mbps, res.SuccessRate*100)
	}

	writeJSONReport(t, "chunk_transfer_results.json", results)
}

// Sanity helper reference so manager import stays intentional across benchmark files.
var _ = manager.NewTransferManager
var _ = fmt.Sprintf
