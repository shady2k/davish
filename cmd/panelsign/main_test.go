package main

import (
	"crypto/mldsa"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestManifestSignatureRejectsChangedBytes(t *testing.T) {
	seed := make([]byte, mldsa.PrivateKeySize)
	key, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DAVISH_PANEL_SIGNING_KEY", base64.StdEncoding.EncodeToString(seed))
	dir := t.TempDir()
	manifest, pub := filepath.Join(dir, "manifest.json"), filepath.Join(dir, "public")
	for path, body := range map[string]string{
		manifest: "{}\n",
		pub:      base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()),
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"sign", manifest}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"verify", manifest, pub}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"verify", manifest, pub}); err == nil {
		t.Fatal("verification accepted changed manifest bytes")
	}
}
