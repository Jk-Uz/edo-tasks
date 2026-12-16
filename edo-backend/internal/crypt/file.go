package crypt

import (
	"bufio"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"io"
)

// Files are encrypted in chunks of chunkSize bytes, each with AES-256-GCM under the file's
// own key (D32). The object starts with a magic and a random nonce prefix; a chunk's nonce
// is the prefix, the chunk number and a "last chunk" flag, so a cut, reordered or changed
// file is detected while it streams. A download never holds the whole file in memory.
const (
	chunkSize   = 64 << 10
	fileMagic   = "EDOF1\x00"
	prefixSize  = 7 // + 4 bytes of chunk number + 1 byte of last flag = the 12-byte GCM nonce
	headerSize  = len(fileMagic) + prefixSize
	maxChunks   = 1<<32 - 1
	tagOverhead = 16
)

// ErrFileInvalid: the stored object is not an encrypted file of this key, or was altered.
var ErrFileInvalid = errors.New("crypt: stored file is invalid or was altered")

// FileKey is one file's own key. It is stored sealed in attachment.file_key.
type FileKey []byte

// NewFileKey makes a file key and returns it with its sealed form for attachment.file_key.
func (v *Vault) NewFileKey() (FileKey, string) {
	k := FileKey(randomBytes(32))
	return k, v.Seal(AttachmentFileKey, string(k))
}

// OpenFileKey opens the sealed form of a file key.
func (v *Vault) OpenFileKey(sealed string) (FileKey, error) {
	s, err := v.Open(AttachmentFileKey, sealed)
	if err != nil {
		return nil, err
	}
	if len(s) != 32 {
		return nil, ErrInvalid
	}
	return FileKey(s), nil
}

// EncryptedSize is the stored size of a file of plainSize bytes.
func EncryptedSize(plainSize int64) int64 {
	chunks := max(1, (plainSize+chunkSize-1)/chunkSize) // an empty file still has one (empty) chunk
	return int64(headerSize) + plainSize + chunks*tagOverhead
}

func nonceFor(prefix []byte, n uint32, last bool) []byte {
	nonce := make([]byte, 12)
	copy(nonce, prefix)
	binary.BigEndian.PutUint32(nonce[prefixSize:], n)
	if last {
		nonce[11] = 1
	}
	return nonce
}

// Encrypt reads the whole plain file from r and writes it encrypted to w.
func Encrypt(w io.Writer, r io.Reader, k FileKey) error {
	aead, err := gcm(k)
	if err != nil {
		return err
	}
	prefix := randomBytes(prefixSize)
	if _, err := io.WriteString(w, fileMagic); err != nil {
		return err
	}
	if _, err := w.Write(prefix); err != nil {
		return err
	}
	cur := make([]byte, chunkSize)
	next := make([]byte, chunkSize)
	n, err := io.ReadFull(r, cur)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	out := make([]byte, 0, chunkSize+tagOverhead)
	for i := uint32(0); ; i++ {
		// Read ahead to know whether this chunk is the last one.
		m := 0
		last := n < chunkSize
		if !last {
			m, err = io.ReadFull(r, next)
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return err
			}
			last = m == 0
		}
		if i == maxChunks && !last {
			return errors.New("crypt: file too large")
		}
		out = aead.Seal(out[:0], nonceFor(prefix, i, last), cur[:n], nil)
		if _, err := w.Write(out); err != nil {
			return err
		}
		if last {
			return nil
		}
		cur, next, n = next, cur, m
	}
}

// Decrypt returns a reader of the plain file stored encrypted in r. Reading past an
// altered or cut chunk fails with ErrFileInvalid.
func Decrypt(r io.Reader, k FileKey) (io.Reader, error) {
	aead, err := gcm(k)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(r, chunkSize+tagOverhead+1)
	head := make([]byte, headerSize)
	if _, err := io.ReadFull(br, head); err != nil || string(head[:len(fileMagic)]) != fileMagic {
		return nil, ErrFileInvalid
	}
	return &decrypter{r: br, aead: aead, prefix: head[len(fileMagic):], buf: make([]byte, chunkSize+tagOverhead)}, nil
}

type decrypter struct {
	r      *bufio.Reader
	aead   cipher.AEAD
	prefix []byte
	buf    []byte
	plain  []byte // decrypted, not yet read
	n      uint32 // next chunk number
	done   bool   // the last chunk was read
}

func (d *decrypter) Read(p []byte) (int, error) {
	for len(d.plain) == 0 {
		if d.done {
			return 0, io.EOF
		}
		if err := d.chunk(); err != nil {
			return 0, err
		}
	}
	n := copy(p, d.plain)
	d.plain = d.plain[n:]
	return n, nil
}

func (d *decrypter) chunk() error {
	m, err := io.ReadFull(d.r, d.buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		if err == io.EOF {
			return ErrFileInvalid // the last chunk is missing
		}
		return err
	}
	last := m < len(d.buf)
	if !last {
		if _, err := d.r.Peek(1); err == io.EOF {
			last = true
		}
	}
	plain, err := d.aead.Open(d.buf[:0], nonceFor(d.prefix, d.n, last), d.buf[:m], nil)
	if err != nil {
		return ErrFileInvalid
	}
	d.plain = plain
	d.n++
	d.done = last
	return nil
}
