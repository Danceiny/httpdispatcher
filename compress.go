package httpdispatcher

import (
	"fmt"

	"github.com/klauspost/compress/zstd"
)

// compressionMagic marks a stored value as compressed: 0x1F and "SES". It is the
// frame header of cached responses in Redis, which old and new pods both read,
// so it and the 100-byte threshold below are copied from hotel/common/utils
// exactly; jsonx_contract_test.go checks the copy byte for byte.
const compressionMagic = "\x1FSES"

// compressionThreshold is the size below which a value is stored as it is.
const compressionThreshold = 100

var (
	zstdEncoder *zstd.Encoder
	zstdDecoder *zstd.Decoder
)

func init() {
	var err error
	zstdEncoder, err = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		panic(fmt.Sprintf("failed to create zstd encoder: %v", err))
	}
	zstdDecoder, err = zstd.NewReader(nil)
	if err != nil {
		panic(fmt.Sprintf("failed to create zstd decoder: %v", err))
	}
}

// compressBytes is utils.Compress: magic plus zstd, or the input unchanged when it
// is short or does not shrink.
func compressBytes(data []byte) []byte {
	if len(data) == 0 || len(data) < compressionThreshold {
		return data
	}
	compressed := zstdEncoder.EncodeAll(data, nil)
	if len(compressed)+len(compressionMagic) >= len(data) {
		return data
	}
	out := make([]byte, 0, len(compressionMagic)+len(compressed))
	out = append(out, compressionMagic...)
	return append(out, compressed...)
}

// compressString is utils.CompressString.
func compressString(s string) []byte { return compressBytes([]byte(s)) }

// isCompressed is utils.IsCompressed.
func isCompressed(data []byte) bool {
	return len(data) >= len(compressionMagic) && string(data[:len(compressionMagic)]) == compressionMagic
}

// decompressBytes is utils.Decompress: data without the magic is returned as it
// is, so values written before compression existed still read.
func decompressBytes(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) < len(compressionMagic) || !isCompressed(data) {
		return data, nil
	}
	out, err := zstdDecoder.DecodeAll(data[len(compressionMagic):], nil)
	if err != nil {
		return nil, fmt.Errorf("failed to decompress data: %w", err)
	}
	return out, nil
}

// decompressString is utils.DecompressString.
func decompressString(data []byte) (string, error) {
	out, err := decompressBytes(data)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
