package benchmarks

import (
	"math/big"
	"testing"
	"time"

	"cipher/network/payments"
	"cipher/network/protocol/chunk"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"proof-of-request/model"
	"proof-of-request/security"
)

func mustTestSignerAndTicket(b *testing.B) (*payments.TicketSigner, payments.RoundTicket, []byte, common.Address) {
	b.Helper()
	// Deterministic key derived from a fixed seed phrase (benchmark-only, never used in production).
	privKey, err := crypto.ToECDSA(crypto.Keccak256([]byte("cipher-benchmark-fixed-seed-v1")))
	if err != nil {
		b.Fatalf("derive key: %v", err)
	}
	chainID := big.NewInt(31337)
	verifyingContract := common.HexToAddress("0x000000000000000000000000000000000000CAFE")
	signer := payments.NewTicketSigner(privKey, chainID, verifyingContract)

	recipient := common.HexToAddress("0x000000000000000000000000000000000000BEEF")
	ticket := payments.RoundTicket{
		Sender:      signer.Address,
		Recipient:   recipient,
		RoundID:     big.NewInt(1),
		LocalIndex:  big.NewInt(0),
		FaceValue:   big.NewInt(1_000_000_000_000_000),
		WinProb:     big.NewInt(100_000_000),
		SenderNonce: big.NewInt(42),
	}
	sig, err := signer.SignTicket(ticket)
	if err != nil {
		b.Fatalf("sign ticket: %v", err)
	}
	return signer, ticket, sig, signer.Address
}

func BenchmarkEIP712_SignTicket(b *testing.B) {
	signer, ticket, _, _ := mustTestSignerAndTicket(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := signer.SignTicket(ticket); err != nil {
			b.Fatalf("SignTicket failed: %v", err)
		}
	}
}

func BenchmarkEIP712_VerifyTicket(b *testing.B) {
	signer, ticket, sig, expected := mustTestSignerAndTicket(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !signer.Verify(ticket, sig, expected) {
			b.Fatal("Verify returned false")
		}
	}
}

func BenchmarkEIP712_RecoverSigner(b *testing.B) {
	signer, ticket, sig, expected := mustTestSignerAndTicket(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := signer.RecoverSigner(ticket, sig)
		if err != nil || got != expected {
			b.Fatalf("RecoverSigner mismatch: got=%s err=%v", got, err)
		}
	}
}

func BenchmarkTicket_Serialize(b *testing.B) {
	_, ticket, sig, _ := mustTestSignerAndTicket(b)
	st := &payments.SignedTicket{Ticket: ticket, Signature: sig}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg, err := chunk.BuildTicket(st)
		if err != nil {
			b.Fatalf("BuildTicket failed: %v", err)
		}
		b.SetBytes(int64(len(msg.Payload)))
	}
}

func BenchmarkTicket_Deserialize(b *testing.B) {
	_, ticket, sig, _ := mustTestSignerAndTicket(b)
	st := &payments.SignedTicket{Ticket: ticket, Signature: sig}
	msg, err := chunk.BuildTicket(st)
	if err != nil {
		b.Fatalf("BuildTicket failed: %v", err)
	}
	b.SetBytes(int64(len(msg.Payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := chunk.ParseTicket(msg.Payload); err != nil {
			b.Fatalf("ParseTicket failed: %v", err)
		}
	}
}

func BenchmarkHashcashPoW_Verify(b *testing.B) {
	for _, diff := range []uint8{2, 3} {
		diff := diff
		b.Run("difficulty_"+string('0'+diff), func(b *testing.B) {
			req := model.Request{
				FileID:    "bench-file-001",
				ClientID:  "bench-client-001",
				Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano(),
				Status:    model.Pending,
			}
			pow := security.GeneratePoW(req, diff)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !security.VerifyPoW(req, pow) {
					b.Fatal("VerifyPoW returned false")
				}
			}
		})
	}
}

func BenchmarkHashcashPoW_Generate(b *testing.B) {
	req := model.Request{
		FileID:    "bench-file-001",
		ClientID:  "bench-client-001",
		Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano(),
		Status:    model.Pending,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = security.GeneratePoW(req, 2)
	}
}
