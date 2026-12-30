package benchmarks

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	mrand "math/rand"
	"testing"
	"time"

	availabilitytypes "cipher/availability/availability-contracts/types"
	"cipher/availability/availability-contracts/verification"
	"cipher/integration/availability"
)

func deterministicChunks(seed int64, count int, chunkSize int) [][]byte {
	rng := mrand.New(mrand.NewSource(seed))
	chunks := make([][]byte, count)
	for i := 0; i < count; i++ {
		buf := make([]byte, chunkSize)
		rng.Read(buf)
		chunks[i] = buf
	}
	return chunks
}

func BenchmarkMerkle_BuildTree(b *testing.B) {
	for _, count := range []int{4, 64, 256, 1024} {
		count := count
		chunkSize := 32 * 1024
		chunks := deterministicChunks(1337, count, chunkSize)
		b.Run(fmt.Sprintf("chunks_%d_32KiB", count), func(b *testing.B) {
			b.SetBytes(int64(count * chunkSize))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := availability.BuildMerkleTreeFromChunks(chunks); err != nil {
					b.Fatalf("BuildMerkleTreeFromChunks failed: %v", err)
				}
			}
		})
	}
}

func BenchmarkMerkle_GenerateProof(b *testing.B) {
	for _, count := range []int{4, 64, 256, 1024} {
		count := count
		chunks := deterministicChunks(1337, count, 32*1024)
		tree, err := availability.BuildMerkleTreeFromChunks(chunks)
		if err != nil {
			b.Fatalf("build tree: %v", err)
		}
		target := count / 2
		b.Run(fmt.Sprintf("chunks_%d", count), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := tree.GenerateProof(target); err != nil {
					b.Fatalf("GenerateProof failed: %v", err)
				}
			}
		})
	}
}

func BenchmarkMerkle_VerifyProof(b *testing.B) {
	for _, count := range []int{4, 64, 256, 1024} {
		count := count
		chunks := deterministicChunks(1337, count, 32*1024)
		tree, err := availability.BuildMerkleTreeFromChunks(chunks)
		if err != nil {
			b.Fatalf("build tree: %v", err)
		}
		target := count / 2
		proof, err := tree.GenerateProof(target)
		if err != nil {
			b.Fatalf("GenerateProof: %v", err)
		}
		// Compute leaf hash using a fresh tree build from chunks (production path).
		singleTree, _ := availability.BuildMerkleTreeFromChunks([][]byte{chunks[target]})
		leafHash := singleTree.Root()
		root := tree.Root()

		b.Run(fmt.Sprintf("chunks_%d", count), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !verification.VerifyMerkleProof(leafHash, target, proof, root) {
					b.Fatal("VerifyMerkleProof returned false")
				}
			}
		})
	}
}

func BenchmarkAvailability_ChallengeResponseVerify(b *testing.B) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("GenerateKey: %v", err)
	}
	chunks := deterministicChunks(2026, 64, 32*1024)
	tree, err := availability.BuildMerkleTreeFromChunks(chunks)
	if err != nil {
		b.Fatalf("BuildMerkleTreeFromChunks: %v", err)
	}
	root := tree.Root()

	now := time.Now().UTC()
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	target := 17

	singleTree, _ := availability.BuildMerkleTreeFromChunks([][]byte{chunks[target]})
	leafHash := singleTree.Root()
	proof, err := tree.GenerateProof(target)
	if err != nil {
		b.Fatalf("GenerateProof: %v", err)
	}

	ch := availabilitytypes.Challenge{
		ChallengeID: "bench-ch-1",
		ContractID:  "bench-contract-1",
		ProviderID:  "provider-1",
		FileID:      "file-1",
		ChunkID:     target,
		Nonce:       nonce,
		CreatedAt:   now,
	}
	digest := verification.ComputeProofDigest(leafHash, nonce, ch.ChallengeID)
	sig := ed25519.Sign(priv, digest)

	resp := verification.ChallengeResponse{
		ChallengeID: ch.ChallengeID,
		ContractID:  ch.ContractID,
		ProviderID:  ch.ProviderID,
		FileID:      ch.FileID,
		ChunkID:     target,
		ChunkHash:   leafHash,
		MerkleProof: proof,
		Signature:   sig,
		RespondedAt: now.Add(5 * time.Millisecond),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ok, err := verification.VerifyChallengeResponse(ch, resp, root, pub, 5*time.Second)
		if !ok || err != nil {
			b.Fatalf("VerifyChallengeResponse failed: ok=%v err=%v", ok, err)
		}
	}
}
