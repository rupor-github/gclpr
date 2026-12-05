package util

import (
	"bytes"
	"crypto/mldsa"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/rupor-github/gclpr/misc"
)

const (
	rpcSigningContext = "gclpr RPC request"
	rpcMagicSize      = 8
	rpcMajorOffset    = rpcMagicSize - 3
	rpcHeaderSize     = rpcMagicSize + sha256.Size
	rpcFrameOverhead  = rpcHeaderSize + mldsa.MLDSA87SignatureSize
)

// SignRPCFrame builds a v3 request frame: magic and version, key ID, payload, then signature.
// The signature covers every preceding byte of the frame.
func SignRPCFrame(payload []byte, keyID [sha256.Size]byte, key *mldsa.PrivateKey) ([]byte, error) {
	if key.PublicKey().Parameters() != mldsa.MLDSA87() {
		return nil, errors.New("RPC signing requires an ML-DSA-87 key")
	}
	if len(payload) > MaxFrameSize-rpcFrameOverhead {
		return nil, fmt.Errorf("RPC payload is too large: %d bytes", len(payload))
	}
	frame := make([]byte, 0, rpcFrameOverhead+len(payload))
	magic := misc.Magic()
	frame = append(frame, magic[:]...)
	frame = append(frame, keyID[:]...)
	frame = append(frame, payload...)
	signature, err := key.Sign(nil, frame, &mldsa.Options{Context: rpcSigningContext})
	if err != nil {
		return nil, fmt.Errorf("cannot sign RPC frame: %w", err)
	}
	return append(frame, signature...), nil
}

// OpenRPCFrame verifies a v3 request frame with an enrolled key and returns its payload.
func OpenRPCFrame(frame []byte, keys TrustedKeys) ([]byte, error) {
	if len(frame) <= rpcFrameOverhead {
		return nil, errors.New("RPC frame is too short")
	}
	// Only major versions must match; minor and patch are still authenticated.
	magic := misc.Magic()
	if !bytes.HasPrefix(frame, magic[:rpcMajorOffset+1]) {
		return nil, fmt.Errorf("incompatible RPC protocol: got %x, expected %x", frame[:rpcMajorOffset+1], magic[:rpcMajorOffset+1])
	}
	keyID := [sha256.Size]byte(frame[rpcMagicSize:rpcHeaderSize])
	key, ok := keys[keyID]
	if !ok {
		return nil, fmt.Errorf("unauthorized RPC key: %x", keyID)
	}
	messageEnd := len(frame) - mldsa.MLDSA87SignatureSize
	if err := mldsa.Verify(key, frame[:messageEnd], frame[messageEnd:], &mldsa.Options{Context: rpcSigningContext}); err != nil {
		return nil, fmt.Errorf("RPC signature verification failed: %w", err)
	}
	return frame[rpcHeaderSize:messageEnd], nil
}
