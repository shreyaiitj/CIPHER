# Reproducible Go benchmark runner for CIPHER (Windows PowerShell)
param(
    [string]$BenchTime = "1s",
    [int]$Count = 3
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..\..")
Set-Location $RepoRoot

$ResultsDir = Join-Path $RepoRoot "benchmarks\results"
New-Item -ItemType Directory -Force -Path $ResultsDir | Out-Null

Write-Host "=== Running CIPHER Microbenchmarks (benchtime=$BenchTime, count=$Count) ===" -ForegroundColor Cyan
go test -run=^$ -bench=. -benchmem -benchtime=$BenchTime -count=$Count `
    ./benchmarks `
    ./network/content/crypto `
    ./network/content/verifier `
    | Tee-Object -FilePath (Join-Path $ResultsDir "microbenchmarks_raw.txt")

Write-Host "=== Running Integration Benchmarks (Chunk Transfer, Peer Scalability, Resilience) ===" -ForegroundColor Cyan
go test -v -count=1 -timeout 5m ./benchmarks -run "^TestBenchmark_" `
    | Tee-Object -FilePath (Join-Path $ResultsDir "integration_benchmarks_raw.txt")

Write-Host "Done. Results saved to $ResultsDir" -ForegroundColor Green
