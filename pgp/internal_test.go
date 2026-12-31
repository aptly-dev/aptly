package pgp

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"

	"github.com/ProtonMail/go-crypto/openpgp"
	. "gopkg.in/check.v1"
)

const (
	testKeyboxTypeEmpty   = 0
	testKeyboxTypeHeader  = 1
	testKeyboxTypeOpenPGP = 2
	testKeyboxTypeX509    = 3
	testKeyboxEphemeral   = 0x0002
)

type GoVerifierSuite struct {
	VerifierSuite
}

var _ = Suite(&GoVerifierSuite{})

func (s *GoVerifierSuite) SetUpTest(c *C) {
	s.verifier = &GoVerifier{}
	s.verifier.AddKeyring("./trusted.gpg")
	s.multisigOneVerifier = &GoVerifier{}
	s.multisigOneVerifier.AddKeyring("./multisig-one.gpg")
	s.multisigBothVerifier = &GoVerifier{}
	s.multisigBothVerifier.AddKeyring("./multisig-both.gpg")

	c.Assert(s.verifier.InitKeyring(false), IsNil)
	c.Assert(s.multisigOneVerifier.InitKeyring(false), IsNil)
	c.Assert(s.multisigBothVerifier.InitKeyring(false), IsNil)
}

type GoSignerSuite struct {
	SignerSuite
}

var _ = Suite(&GoSignerSuite{})

func (s *GoSignerSuite) SetUpTest(c *C) {
	s.keyringNoPassphrase = [2]string{"../system/files/aptly.pub", "../system/files/aptly.sec"}
	s.keyringPassphrase = [2]string{"../system/files/aptly_passphrase.pub", "../system/files/aptly_passphrase.sec"}
	s.passphraseKey = "F30E8CB9CDDE2AF8"
	s.noPassphraseKey = "21DBB89C16DB3E6D"

	s.signer = &GoSigner{}
	s.signer.SetBatch(true)

	s.verifier = &GoVerifier{}
	s.verifier.AddKeyring("../system/files/aptly.pub")
	s.verifier.AddKeyring("../system/files/aptly_passphrase.pub")

	c.Assert(s.verifier.InitKeyring(false), IsNil)

	s.SignerSuite.SetUpTest(c)
}

func (s *GoVerifierSuite) TestClassicKeyringLoads(c *C) {
	verifier := &GoVerifier{}
	verifier.AddKeyring("./trusted.gpg")
	c.Assert(verifier.InitKeyring(false), IsNil)
	c.Assert(len(verifier.trustedKeyring) > 0, Equals, true)
}

func (s *GoVerifierSuite) TestKeyboxKeyringLoads(c *C) {
	dir := c.MkDir()
	keyboxPath := filepath.Join(dir, "trustedkeys.gpg")
	classicKeys := mustReadFile(c, "./trusted.gpg")
	c.Assert(os.WriteFile(keyboxPath, buildKeybox(c, keyboxOpenPGPBlob(classicKeys, 0)), 0o644), IsNil)

	classic := &GoVerifier{}
	classic.AddKeyring("./trusted.gpg")
	c.Assert(classic.InitKeyring(false), IsNil)

	fromKeybox := &GoVerifier{}
	fromKeybox.AddKeyring(keyboxPath)
	c.Assert(fromKeybox.InitKeyring(false), IsNil)
	c.Assert(entityKeyIDs(fromKeybox.trustedKeyring), DeepEquals, entityKeyIDs(classic.trustedKeyring))
}

func (s *GoVerifierSuite) TestKeyboxMixedBlobsLoadOpenPGPKeys(c *C) {
	keyblocks := publicKeyblocksFromFile(c, "./multisig-both.gpg")
	c.Assert(len(keyblocks) >= 2, Equals, true)

	image := buildKeybox(c,
		keyboxTypedBlob(testKeyboxTypeEmpty, nil),
		keyboxTypedBlob(testKeyboxTypeX509, []byte{0x30, 0x00}),
		keyboxOpenPGPBlob(keyblocks[0], 0),
		keyboxOpenPGPBlob(keyblocks[1], testKeyboxEphemeral),
		keyboxOpenPGPBlob(keyblocks[1], 0),
	)

	dir := c.MkDir()
	keyboxPath := filepath.Join(dir, "mixed.kbx")
	c.Assert(os.WriteFile(keyboxPath, image, 0o644), IsNil)

	verifier := &GoVerifier{}
	verifier.AddKeyring(keyboxPath)
	c.Assert(verifier.InitKeyring(false), IsNil)
	c.Assert(len(verifier.trustedKeyring), Equals, 2)
}

func (s *GoVerifierSuite) TestKeyboxMalformedRejected(c *C) {
	keyblock := publicKeyblocksFromFile(c, "./multisig-one.gpg")[0]
	validBlob := keyboxOpenPGPBlob(keyblock, 0)
	header := keyboxHeaderBlob()

	zeroLength := append([]byte{}, header...)
	zeroLength = append(zeroLength, 0, 0, 0, 0, testKeyboxTypeOpenPGP)

	shortBlob := append([]byte{}, header...)
	shortBlob = append(shortBlob, 0, 0, 0, 4, testKeyboxTypeOpenPGP, 1, 0, 0)

	truncated := append(append([]byte{}, header...), validBlob[:8]...)

	outOfRange := append([]byte{}, header...)
	badOffset := append([]byte{}, validBlob...)
	binary.BigEndian.PutUint32(badOffset[8:12], uint32(len(badOffset)))
	binary.BigEndian.PutUint32(badOffset[12:16], 8)
	outOfRange = append(outOfRange, badOffset...)

	corruptLast := append([]byte{}, header...)
	corruptLast = append(corruptLast, validBlob...)
	corruptLast = append(corruptLast, validBlob[:len(validBlob)-1]...)

	zeroKeyblock := append([]byte{}, header...)
	emptyPayload := keyboxOpenPGPBlob(nil, 0)
	binary.BigEndian.PutUint32(emptyPayload[12:16], 0)
	zeroKeyblock = append(zeroKeyblock, emptyPayload...)

	headerOffset := append([]byte{}, header...)
	badStart := append([]byte{}, validBlob...)
	binary.BigEndian.PutUint32(badStart[8:12], 8)
	headerOffset = append(headerOffset, badStart...)

	partialCorrupt := append([]byte{}, header...)
	partialCorrupt = append(partialCorrupt, validBlob...)
	badPayload := append([]byte{}, validBlob...)
	for i := 16; i < len(badPayload); i++ {
		badPayload[i] ^= 0xff
	}
	partialCorrupt = append(partialCorrupt, badPayload...)

	trailingGarbage := append([]byte{}, header...)
	trailingGarbage = append(trailingGarbage, keyboxOpenPGPBlob(append(append([]byte{}, keyblock...), 0xff, 0x00, 0x01), 0)...)

	cases := []struct {
		name  string
		image []byte
	}{
		{"length-zero", zeroLength},
		{"length-too-small", shortBlob},
		{"truncated", truncated},
		{"keyblock-out-of-range", outOfRange},
		{"corrupt-last-blob", corruptLast},
		{"keyblock-length-zero", zeroKeyblock},
		{"keyblock-offset-in-header", headerOffset},
		{"valid-then-corrupt-keyblock", partialCorrupt},
		{"valid-keyblock-with-trailing-garbage", trailingGarbage},
	}

	dir := c.MkDir()
	for _, tc := range cases {
		path := filepath.Join(dir, tc.name+".kbx")
		c.Assert(os.WriteFile(path, tc.image, 0o644), IsNil)

		verifier := &GoVerifier{}
		verifier.AddKeyring(path)
		err := verifier.InitKeyring(false)
		c.Assert(err, NotNil, Commentf("%s", tc.name))
		c.Assert(len(verifier.trustedKeyring), Equals, 0, Commentf("%s", tc.name))
	}
}

func (s *GoVerifierSuite) TestEmptyKeyringFileLoads(c *C) {
	dir := c.MkDir()
	emptyPath := filepath.Join(dir, "empty.gpg")
	c.Assert(os.WriteFile(emptyPath, nil, 0o644), IsNil)

	verifier := &GoVerifier{}
	verifier.AddKeyring(emptyPath)
	c.Assert(verifier.InitKeyring(false), IsNil)
	c.Assert(len(verifier.trustedKeyring), Equals, 0)
}

func (s *GoSignerSuite) TestInitPublicKeyboxWithExplicitKeyRef(c *C) {
	dir := c.MkDir()
	pubPath := filepath.Join(dir, "pubring.gpg")
	secPath := filepath.Join(dir, "secring.gpg")
	pubBytes := mustReadFile(c, "../system/files/aptly.pub")
	c.Assert(os.WriteFile(pubPath, pubBytes, 0o644), IsNil)
	c.Assert(os.WriteFile(secPath, buildKeybox(c, keyboxOpenPGPBlob(pubBytes, 0)), 0o644), IsNil)

	signer := &GoSigner{}
	signer.SetBatch(true)
	signer.SetKeyRing(pubPath, secPath)
	signer.SetKey(string(s.noPassphraseKey))

	err := signer.Init()
	c.Assert(err, NotNil)
	c.Assert(err, ErrorMatches, "selected signing key has no private key")
}

func mustReadFile(c *C, name string) []byte {
	data, err := os.ReadFile(name)
	c.Assert(err, IsNil)
	return data
}

func publicKeyblocksFromFile(c *C, name string) [][]byte {
	entities, err := openpgp.ReadKeyRing(bytes.NewReader(mustReadFile(c, name)))
	c.Assert(err, IsNil)
	c.Assert(len(entities) > 0, Equals, true)

	blocks := make([][]byte, 0, len(entities))
	for _, entity := range entities {
		var buf bytes.Buffer
		c.Assert(entity.Serialize(&buf), IsNil)
		blocks = append(blocks, buf.Bytes())
	}
	return blocks
}

func entityKeyIDs(entities openpgp.EntityList) []uint64 {
	ids := make([]uint64, 0, len(entities))
	for _, entity := range entities {
		ids = append(ids, entity.PrimaryKey.KeyId)
	}
	return ids
}

func keyboxHeaderBlob() []byte {
	blob := make([]byte, 32)
	binary.BigEndian.PutUint32(blob[0:4], uint32(len(blob)))
	blob[4] = testKeyboxTypeHeader
	blob[5] = 1
	copy(blob[8:12], []byte("KBXf"))
	return blob
}

func keyboxOpenPGPBlob(keyblock []byte, flags uint16) []byte {
	const headerLen = 16
	blob := make([]byte, headerLen+len(keyblock))
	binary.BigEndian.PutUint32(blob[0:4], uint32(len(blob)))
	blob[4] = testKeyboxTypeOpenPGP
	blob[5] = 1
	binary.BigEndian.PutUint16(blob[6:8], flags)
	binary.BigEndian.PutUint32(blob[8:12], headerLen)
	binary.BigEndian.PutUint32(blob[12:16], uint32(len(keyblock)))
	copy(blob[headerLen:], keyblock)
	return blob
}

func keyboxTypedBlob(blobType byte, payload []byte) []byte {
	blob := make([]byte, 5+len(payload))
	binary.BigEndian.PutUint32(blob[0:4], uint32(len(blob)))
	blob[4] = blobType
	copy(blob[5:], payload)
	return blob
}

func buildKeybox(c *C, blobs ...[]byte) []byte {
	c.Assert(len(blobs) > 0, Equals, true)
	image := keyboxHeaderBlob()
	for _, blob := range blobs {
		image = append(image, blob...)
	}
	return image
}
