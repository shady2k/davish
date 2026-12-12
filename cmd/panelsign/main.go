// Command panelsign signs and verifies the Server Panel component's manifest
// with ML-DSA-65 (docs/panel-release.md).
//
//	panelsign sign <manifest>             writes <manifest>.sig; the key is read
//	                                      from DAVISH_PANEL_SIGNING_KEY
//	panelsign verify <manifest> <public key file>
//	                                      checks <manifest>.sig against a pinned
//	                                      ML-DSA-65 public key (base64)
//
// The panel signature is deliberately separate from the app updater's ed25519
// key in cmd/updatesign: one key signs what Davish updates itself from, the
// other what nocx downloads as the panel component. One compromise must not
// reach the other, so neither key is accepted for the other purpose.
package main

import (
	"crypto/mldsa"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

// panelSigningContext matches nocx's update.ComponentManifestContext. It is the
// domain separation that stops a signature made for a nocx release manifest from
// being replayed as a component manifest, or the other way around.
const panelSigningContext = "nocx-component-manifest-v1"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "panelsign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 2 && args[0] == "sign" {
		return sign(args[1])
	}
	if len(args) == 3 && args[0] == "verify" {
		return verify(args[1], args[2])
	}
	return fmt.Errorf("usage: panelsign sign <manifest> | verify <manifest> <public key file>")
}

// sign signs a component manifest's exact bytes with the panel key. The
// signature is detached, standard base64, with the trailing newline nocx reads.
func sign(path string) error {
	raw := strings.TrimSpace(os.Getenv("DAVISH_PANEL_SIGNING_KEY"))
	if raw == "" {
		return fmt.Errorf("DAVISH_PANEL_SIGNING_KEY is empty; export the base64 ML-DSA-65 seed before signing")
	}
	seed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return fmt.Errorf("DAVISH_PANEL_SIGNING_KEY is not base64: %w", err)
	}
	if len(seed) != mldsa.PrivateKeySize {
		return fmt.Errorf("DAVISH_PANEL_SIGNING_KEY decodes to %d bytes, want %d", len(seed), mldsa.PrivateKeySize)
	}
	key, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		return fmt.Errorf("load the ML-DSA-65 signing key: %w", err)
	}
	body, err := os.ReadFile(path) //nolint:gosec // the maintainer names the manifest
	if err != nil {
		return err
	}
	// The context, not the file name, is what separates this from every other
	// use of an ML-DSA key; it is signed together with the bytes.
	sig, err := key.Sign(nil, body, &mldsa.Options{Context: panelSigningContext})
	if err != nil {
		return fmt.Errorf("sign the component manifest: %w", err)
	}
	return os.WriteFile(path+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644) //nolint:gosec // a signature is public
}

// verify checks a component manifest's detached signature against a pinned
// public key, with the same context sign used. It is the release's own check,
// run by somebody who did not hold the seed: the signer reports what it wrote,
// and this says whether what nocx will read proves it. The key is the one nocx
// compiles in, so a signature that passes here and is refused there means the
// two builds disagree about the key, which is worth learning before a person
// presses "Download".
func verify(manifestPath, publicKeyPath string) error {
	rawKey, err := os.ReadFile(publicKeyPath) //nolint:gosec // the maintainer names the public key
	if err != nil {
		return err
	}
	keyBytes, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(rawKey)), ""))
	if err != nil {
		return fmt.Errorf("%s is not base64: %w", publicKeyPath, err)
	}
	if len(keyBytes) != mldsa.MLDSA65PublicKeySize {
		return fmt.Errorf("%s decodes to %d bytes, want %d", publicKeyPath, len(keyBytes), mldsa.MLDSA65PublicKeySize)
	}
	key, err := mldsa.NewPublicKey(mldsa.MLDSA65(), keyBytes)
	if err != nil {
		return fmt.Errorf("load the ML-DSA-65 public key: %w", err)
	}
	rawSig, err := os.ReadFile(manifestPath + ".sig") //nolint:gosec // beside the manifest it signs
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(rawSig)), ""))
	if err != nil {
		return fmt.Errorf("%s.sig is not base64: %w", manifestPath, err)
	}
	body, err := os.ReadFile(manifestPath) //nolint:gosec // the maintainer names the manifest
	if err != nil {
		return err
	}
	if err := mldsa.Verify(key, body, sig, &mldsa.Options{Context: panelSigningContext}); err != nil {
		return fmt.Errorf("%s.sig does not verify against %s: %w", manifestPath, publicKeyPath, err)
	}
	fmt.Printf("%s verifies against %s\n", manifestPath+".sig", publicKeyPath)
	return nil
}
