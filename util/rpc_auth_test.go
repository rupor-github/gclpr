package util

import (
	"bytes"
	"crypto/mldsa"
	"crypto/sha256"
	"testing"
)

func TestOpenRPCFrame(t *testing.T) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatal(err)
	}
	pub := key.PublicKey()
	keyID := sha256.Sum256(pub.Bytes())
	payload := []byte("RPC payload")
	frame, err := SignRPCFrame(payload, keyID, key)
	if err != nil {
		t.Fatal(err)
	}
	trusted := TrustedKeys{keyID: pub}
	got, err := OpenRPCFrame(frame, trusted)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("OpenRPCFrame: got %q, %v; want %q", got, err, payload)
	}

	// Enroll the same public key under another ID to exercise the signature check
	// rather than relying on the trusted-key lookup to reject tampered headers.
	changedID := keyID
	changedID[0] ^= 1
	trusted[changedID] = pub
	for _, tc := range []struct {
		name   string
		offset int
	}{
		{"minor version", rpcMajorOffset + 1},
		{"patch version", rpcMajorOffset + 2},
		{"key ID", rpcMagicSize},
		{"payload", rpcHeaderSize},
		{"signature", len(frame) - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := bytes.Clone(frame)
			changed[tc.offset] ^= 1
			if _, err := OpenRPCFrame(changed, trusted); err == nil {
				t.Fatalf("accepted a frame with a changed %s", tc.name)
			}
		})
	}

	for _, tc := range []struct {
		name       string
		offset     int
		compatible bool
	}{
		{"different major", rpcMajorOffset, false},
		{"different minor", rpcMajorOffset + 1, true},
		{"different patch", rpcMajorOffset + 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := bytes.Clone(frame[:len(frame)-mldsa.MLDSA87SignatureSize])
			message[tc.offset] ^= 1
			signature, err := key.Sign(nil, message, &mldsa.Options{Context: rpcSigningContext})
			if err != nil {
				t.Fatal(err)
			}
			got, err := OpenRPCFrame(append(message, signature...), trusted)
			if tc.compatible {
				if err != nil || !bytes.Equal(got, payload) {
					t.Fatalf("got %q, %v; want %q", got, err, payload)
				}
			} else if err == nil {
				t.Fatal("accepted a valid frame from a different major version")
			}
		})
	}
}

func TestSignRPCFrameRejectsDifferentParameterSet(t *testing.T) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		t.Fatal(err)
	}
	keyID := sha256.Sum256(key.PublicKey().Bytes())
	if _, err := SignRPCFrame([]byte("RPC payload"), keyID, key); err == nil {
		t.Fatal("accepted an ML-DSA-44 signing key")
	}
}
