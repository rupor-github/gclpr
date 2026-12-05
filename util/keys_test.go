package util

import (
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateAndReadKey(t *testing.T) {
	home := t.TempDir()
	key, err := CreateKey(home)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := CreateKey(home); !errors.Is(err, os.ErrExist) {
		t.Fatalf("creating an existing key: got %v, want file exists", err)
	}
	reloaded, err := ReadKey(home)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Equal(key) {
		t.Fatal("reloaded key differs from the original")
	}
}

func TestReadKey(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		if _, err := ReadKey(t.TempDir()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reading a missing key: got %v, want file not found", err)
		}
	})

	t.Run("invalid directory", func(t *testing.T) {
		home := t.TempDir()
		writeKeyTestFile(t, filepath.Join(home, ".gclpr"), "not a directory", 0600)
		if _, err := ReadKey(home); err == nil {
			t.Fatal("read a key without a key directory")
		}
	})

	t.Run("invalid seed", func(t *testing.T) {
		home := t.TempDir()
		kd := makeKeyTestDir(t, home)
		writeKeyTestFile(t, filepath.Join(kd, privateKeyFile), "short", 0600)
		if _, err := ReadKey(home); err == nil {
			t.Fatal("accepted an invalid seed")
		}
	})

	t.Run("v2 identity", func(t *testing.T) {
		home := t.TempDir()
		kd := makeKeyTestDir(t, home)
		legacy := map[string]string{"key": strings.Repeat("k", 64), "key.pub": strings.Repeat("p", 32)}
		for name, content := range legacy {
			writeKeyTestFile(t, filepath.Join(kd, name), content, 0600)
		}
		if _, err := ReadKey(home); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reading a v2 identity: got %v, want file not found", err)
		}
		if _, err := CreateKey(home); err != nil {
			t.Fatal(err)
		}
		for name, want := range legacy {
			got, err := os.ReadFile(filepath.Join(kd, name))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("changed v2 file %s", name)
			}
		}
	})
}

func TestReadTrustedKeys(t *testing.T) {
	first := generateTestPublicKey(t)
	second := generateTestPublicKey(t)
	encode := base64.StdEncoding.EncodeToString
	legacyKey := strings.Repeat("a", 64)
	draftKey, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		content string
		want    []*mldsa.PublicKey
	}{
		{"multiple keys and comments", "# comment\n" + encode(first.Bytes()) + "\n\n" + encode(second.Bytes()) + "\n",
			[]*mldsa.PublicKey{first, second}},
		{"CRLF, BOM and whitespace", "\ufeff  " + encode(first.Bytes()) + "\r\n", []*mldsa.PublicKey{first}},
		{"invalid and duplicate entries", "not-base64\n" + legacyKey + "\n" + strings.Repeat(encode(first.Bytes())+"\n", 2),
			[]*mldsa.PublicKey{first}},
		{"legacy keys only", legacyKey + "\n", nil},
		{"ML-DSA-44 key only", encode(draftKey.PublicKey().Bytes()) + "\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			kd := makeKeyTestDir(t, home)
			writeKeyTestFile(t, filepath.Join(kd, trustedKeyFile), tc.content, 0644)
			keys, err := ReadTrustedKeys(home)
			if len(tc.want) == 0 {
				if err == nil {
					t.Fatal("accepted a trust list with no ML-DSA-87 keys")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(keys) != len(tc.want) {
				t.Fatalf("got %d keys, want %d", len(keys), len(tc.want))
			}
			for _, pk := range tc.want {
				stored := keys[sha256.Sum256(pk.Bytes())]
				if stored == nil || !stored.Equal(pk) {
					t.Error("trusted key not found by its fingerprint")
				}
			}
		})
	}
}

func TestReadTrustedKeysMissing(t *testing.T) {
	home := t.TempDir()
	if _, err := ReadTrustedKeys(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading a missing trust list: got %v, want file not found", err)
	}
}

func makeKeyTestDir(t *testing.T, home string) string {
	t.Helper()
	kd := filepath.Join(home, ".gclpr")
	if err := os.Mkdir(kd, 0700); err != nil {
		t.Fatal(err)
	}
	return kd
}

func writeKeyTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func generateTestPublicKey(t *testing.T) *mldsa.PublicKey {
	t.Helper()
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatal(err)
	}
	return key.PublicKey()
}
