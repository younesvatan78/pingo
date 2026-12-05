//go:build ignore

// signsums signs a release's SHA256SUMS.txt for Pingo's updater: it writes the base64
// Ed25519 signature of the file to <file>.sig. The key is the base64 32-byte seed in
// $PINGO_UPDATE_KEY (a GitHub Actions secret). Run: go run scripts/signsums/main.go build/SHA256SUMS.txt
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

func main() {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("PINGO_UPDATE_KEY")))
	if err != nil || len(seed) != ed25519.SeedSize {
		fmt.Fprintln(os.Stderr, "signsums: PINGO_UPDATE_KEY must be a base64 32-byte seed")
		os.Exit(1)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "signsums:", err)
		os.Exit(1)
	}
	key := ed25519.NewKeyFromSeed(seed)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, data))
	if err := os.WriteFile(os.Args[1]+".sig", []byte(sig+"\n"), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "signsums:", err)
		os.Exit(1)
	}
	fmt.Printf("signed %s (public key %s)\n", os.Args[1], base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
}
