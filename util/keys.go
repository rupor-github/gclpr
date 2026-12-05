package util

import (
	"bytes"
	"crypto/mldsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

const (
	privateKeyFile = "key.mldsa87"
	trustedKeyFile = "trusted.mldsa87"
)

// TrustedKeys indexes the server's ML-DSA-87 public keys by the SHA-256 hash of their encoding.
type TrustedKeys map[[sha256.Size]byte]*mldsa.PublicKey

// ReadKey loads the client's ML-DSA-87 key from its private seed.
func ReadKey(home string) (*mldsa.PrivateKey, error) {
	fn := filepath.Join(home, ".gclpr", privateKeyFile)
	if err := checkPermissions(fn, false); err != nil {
		return nil, fmt.Errorf("cannot use private key: %w", err)
	}
	seed, err := os.ReadFile(fn)
	if err != nil {
		return nil, fmt.Errorf("cannot read private key: %w", err)
	}
	defer clear(seed)
	key, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), seed)
	if err != nil {
		return nil, fmt.Errorf("cannot decode private key %s: %w", fn, err)
	}
	return key, nil
}

// CreateKey generates and saves an ML-DSA-87 key without replacing an existing identity.
func CreateKey(home string) (*mldsa.PrivateKey, error) {
	kd := filepath.Join(home, ".gclpr")
	if err := os.MkdirAll(kd, 0700); err != nil {
		return nil, fmt.Errorf("cannot create keys directory %s: %w", kd, err)
	}
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		return nil, fmt.Errorf("cannot generate private key: %w", err)
	}

	fn := filepath.Join(kd, privateKeyFile)
	file, err := os.OpenFile(fn, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("cannot create private key: %w", err)
	}
	// Check inherited Windows permissions before writing the seed.
	if err = checkPermissions(fn, false); err == nil {
		seed := key.Bytes()
		_, err = file.Write(seed)
		clear(seed)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, fmt.Errorf("cannot save private key %s: %w", fn, errors.Join(err, os.Remove(fn)))
	}
	return key, nil
}

// ReadTrustedKeys reads one base64-encoded ML-DSA-87 public key per line.
func ReadTrustedKeys(home string) (TrustedKeys, error) {
	fn := filepath.Join(home, ".gclpr", trustedKeyFile)
	if err := checkPermissions(fn, true); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("enroll clients by adding their gclpr genkey output to %s: %w", fn, err)
		}
		return nil, fmt.Errorf("cannot use trusted keys file %s: %w", fn, err)
	}
	content, err := os.ReadFile(fn)
	if err != nil {
		return nil, fmt.Errorf("cannot read trusted keys: %w", err)
	}

	keys := make(TrustedKeys)
	line := 0
	for b := range bytes.SplitSeq(bytes.TrimPrefix(content, []byte("\ufeff")), []byte{'\n'}) {
		line++
		b = bytes.TrimSpace(b)
		if len(b) == 0 || b[0] == '#' {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(string(b))
		if err != nil {
			log.Printf("Ignoring invalid base64 key in %s:%d: %v", fn, line, err)
			continue
		}
		key, err := mldsa.NewPublicKey(mldsa.MLDSA87(), decoded)
		if err != nil {
			log.Printf("Ignoring invalid ML-DSA-87 key in %s:%d: %v", fn, line, err)
			continue
		}
		keys[sha256.Sum256(decoded)] = key
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("no ML-DSA-87 public keys in %s; enroll a client using gclpr genkey", fn)
	}
	return keys, nil
}

// ----------------------------------------------------------------------------
// Rest of the code calculates GnuPG compatible keygrip for ed25519 public key
// We may want to sent it out instead of public key itself one day.
//
// Ref: https://github.com/romanz/trezor-agent/blob/master/libagent/gpg/protocol.py
// ----------------------------------------------------------------------------

// bignum2bytes converts an unsigned integer to MSB-first byte slice with specified size.
func bignum2bytes(num string, size int) []byte {
	data, err := hex.DecodeString(num)
	if err != nil {
		log.Printf("Unable to decode [%s]: %s", num, err.Error())
		return nil
	}
	buf := make([]byte, size)
	for i := range buf {
		buf[i] = 0
	}
	for i, j := max(0, size-len(data)), 0; i < size; i, j = i+1, j+1 {
		buf[i] = data[j]

	}
	return buf
}

type part struct {
	name  string
	value []byte
}

// compute calculates a SHA-1 hash over S-expression encoded parts for GPG keygrip computation.
func compute(parts []part) []byte {
	h := new(bytes.Buffer)
	for i := range parts {
		// buuld Rivest's S-exp
		if _, err := fmt.Fprintf(h, "(%d:%s%d:%s)", len(parts[i].name), parts[i].name, len(parts[i].value), parts[i].value); err != nil {
			log.Printf("IO error in keygrip compute: %s", err.Error())
			return nil
		}
	}
	s := sha1.Sum(h.Bytes())
	return s[:]
}

// GPGKeyGripED25519 computes GPG keygrip for Ed25519 public keys.
func GPGKeyGripED25519(pk [32]byte) []byte {
	p := bignum2bytes(ed25519_p, 32)
	b := bignum2bytes(ed25519_b, 32)
	g := bignum2bytes(ed25519_g, 65)
	n := bignum2bytes(ed25519_n, 32)
	if p == nil || b == nil || g == nil || n == nil {
		return nil
	}
	return compute(
		[]part{
			{name: "p", value: p},
			{name: "a", value: []byte{1}},
			{name: "b", value: b},
			{name: "g", value: g},
			{name: "n", value: n},
			{name: "q", value: pk[:]},
		},
	)
}
