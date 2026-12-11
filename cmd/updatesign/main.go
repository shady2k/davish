// Command updatesign makes the ed25519 key the self-updater trusts and signs
// release checksums with it (.claude/docs/adr/0009-self-update.md), and signs
// the Server Panel component's manifest with ML-DSA-65 (docs/panel-release.md).
//
//	updatesign gen <private key file>   prints the public key to embed
//	updatesign sign <file>              writes <file>.sig; the key is read
//	                                    from DAVISH_UPDATE_KEY (base64 seed)
//	updatesign panel-sign <manifest>    writes <manifest>.sig; the key is read
//	                                    from DAVISH_PANEL_SIGNING_KEY
//	updatesign panel-verify <manifest> <public key file>
//	                                    checks <manifest>.sig against a pinned
//	                                    ML-DSA-65 public key (base64)
//
// The two signatures are deliberately different: the app's updater key signs
// what Davish updates itself from, and the panel key signs what nocx downloads
// as the panel component. One compromise must not reach the other, so neither
// key is accepted for the other purpose.
package main

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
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
		fmt.Fprintln(os.Stderr, "updatesign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 3 && args[0] == "panel-verify" {
		return panelVerify(args[1], args[2])
	}
	if len(args) != 2 {
		return fmt.Errorf("usage: updatesign gen <key file> | sign <file> | panel-sign <manifest> | panel-verify <manifest> <public key file>")
	}
	switch args[0] {
	case "gen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		seed := base64.StdEncoding.EncodeToString(priv.Seed())
		// O_EXCL: never overwrite a key releases already depend on.
		f, err := os.OpenFile(args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the maintainer names the file
		if err != nil {
			return err
		}
		if _, err := f.WriteString(seed + "\n"); err != nil {
			f.Close() //nolint:errcheck,gosec // already failing
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return nil
	case "sign":
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("DAVISH_UPDATE_KEY")))
		if err != nil || len(seed) != ed25519.SeedSize {
			return fmt.Errorf("DAVISH_UPDATE_KEY is not a base64 ed25519 seed")
		}
		data, err := os.ReadFile(args[1]) //nolint:gosec // the maintainer names the file
		if err != nil {
			return err
		}
		sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), data)
		return os.WriteFile(args[1]+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644) //nolint:gosec // a signature is public
	case "panel-sign":
		return panelSign(args[1])
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// panelSign signs a component manifest's exact bytes with the panel key. The
// signature is detached, standard base64, with the trailing newline nocx reads.
func panelSign(path string) error {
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

// panelVerify checks a component manifest's detached signature against a
// pinned public key, with the same context panel-sign used. It is the release's
// own check, run by somebody who did not hold the seed: the signer reports what
// it wrote, and this says whether what nocx will read proves it. The key is the
// one nocx compiles in, so a signature that passes here and is refused there
// means the two builds disagree about the key, which is worth learning before a
// person presses "Download".
func panelVerify(manifestPath, publicKeyPath string) error {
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
