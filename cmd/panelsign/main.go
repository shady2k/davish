// Command panelsign signs and verifies nocx Server Panel manifests.
package main

import (
	"crypto/mldsa"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

// The context is part of nocx's component signature contract.
const signingContext = "nocx-component-manifest-v1"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "sign":
		return sign(args[1])
	case len(args) == 3 && args[0] == "verify":
		return verify(args[1], args[2])
	default:
		return errors.New("usage: panelsign sign <manifest> | panelsign verify <manifest> <public-key-file>")
	}
}

func sign(path string) error {
	seed, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(os.Getenv("DAVISH_PANEL_SIGNING_KEY")))
	defer clear(seed)
	if err != nil || len(seed) != mldsa.PrivateKeySize {
		return errors.New("DAVISH_PANEL_SIGNING_KEY must contain a base64 ML-DSA-65 seed")
	}
	key, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(path) //nolint:gosec // The caller supplies the manifest path.
	if err != nil {
		return err
	}
	sig, err := key.Sign(nil, body, &mldsa.Options{Context: signingContext})
	if err != nil {
		return err
	}
	return os.WriteFile(path+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o600) //nolint:gosec // The signature sits beside the manifest selected by the caller.
}

func verify(path, publicKeyPath string) error {
	rawKey, err := os.ReadFile(publicKeyPath) //nolint:gosec // The caller supplies the public key path.
	if err != nil {
		return err
	}
	keyBytes, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(rawKey)))
	if err != nil {
		return err
	}
	key, err := mldsa.NewPublicKey(mldsa.MLDSA65(), keyBytes)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(path) //nolint:gosec // The caller supplies the manifest path.
	if err != nil {
		return err
	}
	rawSig, err := os.ReadFile(path + ".sig") //nolint:gosec // The signature sits beside the selected manifest.
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(rawSig)))
	if err != nil {
		return err
	}
	return mldsa.Verify(key, body, sig, &mldsa.Options{Context: signingContext})
}
