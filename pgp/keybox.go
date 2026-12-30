package pgp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// GnuPG 2.1+ stores file-backed keyrings in the keybox format (pubring.kbx).
// A keybox is a sequence of blobs, not an OpenPGP packet stream, so the raw
// bytes cannot be passed to openpgp.ReadKeyRing. Layout reference:
// kbx/keybox-blob.c in the GnuPG sources. Integers are big-endian; offsets
// are relative to the start of the blob.
//
// Header blob (type 1):
//
//	u32 length, u8 type, u8 version, u16 flags, magic "KBXf" at offset 8
//
// OpenPGP blob (type 2):
//
//	u16 flags at offset 6 (bit 1 = ephemeral)
//	u32 keyblock offset at offset 8
//	u32 keyblock length at offset 12
const (
	kbxMagic            = "KBXf"
	kbxTypeHeader       = 1
	kbxTypeOpenPGP      = 2
	kbxFlagEphemeral    = 0x0002
	kbxMinBlobLen       = 5
	kbxOpenPGPHeaderLen = 16
	kbxMagicOffset      = 8
)

func isKeybox(data []byte) bool {
	return len(data) >= kbxMagicOffset+len(kbxMagic) &&
		data[4] == kbxTypeHeader &&
		string(data[kbxMagicOffset:kbxMagicOffset+len(kbxMagic)]) == kbxMagic
}

// extractOpenPGPFromKeybox walks every blob and concatenates the OpenPGP
// keyblocks. Header, empty, X.509 and ephemeral blobs are skipped. Any
// malformed blob aborts the whole read so callers never observe a partial
// keyring.
func extractOpenPGPFromKeybox(data []byte) ([]byte, error) {
	var packets []byte
	offset := 0

	for offset < len(data) {
		remaining := data[offset:]
		if len(remaining) < kbxMinBlobLen {
			return nil, fmt.Errorf("truncated keybox blob at offset %d", offset)
		}

		blobLen := binary.BigEndian.Uint32(remaining[:4])
		if blobLen == 0 || blobLen < kbxMinBlobLen {
			return nil, fmt.Errorf("invalid keybox blob length %d at offset %d", blobLen, offset)
		}
		if uint64(blobLen) > uint64(len(remaining)) {
			return nil, fmt.Errorf("keybox blob at offset %d length %d exceeds remaining %d bytes", offset, blobLen, len(remaining))
		}

		blob := remaining[:blobLen]
		if blob[4] == kbxTypeOpenPGP {
			keyblock, err := openPGPKeyblock(blob, offset)
			if err != nil {
				return nil, err
			}
			if keyblock != nil {
				if err := validateOpenPGPKeyblock(keyblock, offset); err != nil {
					return nil, err
				}
				packets = append(packets, keyblock...)
			}
		}

		offset += int(blobLen)
	}

	return packets, nil
}

func openPGPKeyblock(blob []byte, fileOffset int) ([]byte, error) {
	if len(blob) < kbxOpenPGPHeaderLen {
		return nil, fmt.Errorf("truncated OpenPGP keybox blob at offset %d", fileOffset)
	}

	flags := binary.BigEndian.Uint16(blob[6:8])
	keyblockOffset := binary.BigEndian.Uint32(blob[8:12])
	keyblockLen := binary.BigEndian.Uint32(blob[12:16])
	if keyblockLen == 0 {
		return nil, fmt.Errorf("OpenPGP keyblock in blob at offset %d has length 0", fileOffset)
	}
	if keyblockOffset < kbxOpenPGPHeaderLen {
		return nil, fmt.Errorf("OpenPGP keyblock in blob at offset %d starts inside the blob header", fileOffset)
	}
	end := uint64(keyblockOffset) + uint64(keyblockLen)
	if end > uint64(len(blob)) {
		return nil, fmt.Errorf("OpenPGP keyblock in blob at offset %d is outside the blob", fileOffset)
	}
	if flags&kbxFlagEphemeral != 0 {
		return nil, nil
	}

	return blob[int(keyblockOffset):int(end)], nil
}

func validateOpenPGPKeyblock(keyblock []byte, fileOffset int) error {
	packets := packet.NewReader(bytes.NewReader(keyblock))
	count := 0
	for {
		_, err := openpgp.ReadEntity(packets)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid OpenPGP keyblock in keybox blob at offset %d: %w", fileOffset, err)
		}
		count++
	}
	if count == 0 {
		return fmt.Errorf("OpenPGP keyblock in keybox blob at offset %d contains no keys", fileOffset)
	}
	return nil
}
