package backup

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/scrypt"
)

// Archives can be encrypted with a passphrase. Format: the magic, a random
// salt, then AES-256-GCM chunks of chunkSize plaintext bytes (STREAM
// construction: the nonce holds the chunk counter and a flag that is set on
// the last chunk, so truncation and reordering are detected). The key comes
// from scrypt.
const (
	encMagic  = "K12RENC1"
	chunkSize = 64 * 1024
	saltSize  = 16
)

// ErrWrongPassphrase is returned when an archive cannot be decrypted.
var ErrWrongPassphrase = errors.New("backup: cannot decrypt (wrong passphrase or corrupted archive)")

func deriveKey(passphrase string, salt []byte) ([]byte, error) {
	return scrypt.Key([]byte(passphrase), salt, 1<<15, 8, 1, 32)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func chunkNonce(counter uint64, last bool) []byte {
	n := make([]byte, 12)
	binary.BigEndian.PutUint64(n, counter)
	if last {
		n[8] = 1
	}
	return n
}

type encryptWriter struct {
	w       io.Writer
	aead    cipher.AEAD
	buf     []byte
	counter uint64
	err     error
}

// NewEncryptWriter encrypts everything written to it into w. Close must be
// called to write the last chunk; it does not close w.
func NewEncryptWriter(w io.Writer, passphrase string) (io.WriteCloser, error) {
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, err := deriveKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(append([]byte(encMagic), salt...)); err != nil {
		return nil, err
	}
	return &encryptWriter{w: w, aead: aead, buf: make([]byte, 0, chunkSize)}, nil
}

func (e *encryptWriter) flush(last bool) {
	if e.err != nil {
		return
	}
	_, e.err = e.w.Write(e.aead.Seal(nil, chunkNonce(e.counter, last), e.buf, nil))
	e.counter++
	e.buf = e.buf[:0]
}

func (e *encryptWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && e.err == nil {
		if len(e.buf) == chunkSize { // more data follows: not the last chunk
			e.flush(false)
		}
		c := min(chunkSize-len(e.buf), len(p))
		e.buf = append(e.buf, p[:c]...)
		p = p[c:]
	}
	return n, e.err
}

func (e *encryptWriter) Close() error {
	e.flush(true)
	return e.err
}

// IsEncrypted reports whether the stream starts with the encryption magic.
func IsEncrypted(br *bufio.Reader) bool {
	b, err := br.Peek(len(encMagic))
	return err == nil && string(b) == encMagic
}

type decryptReader struct {
	r       *bufio.Reader
	aead    cipher.AEAD
	plain   []byte
	counter uint64
	done    bool
	err     error
}

// NewDecryptReader returns the plaintext of an archive written by NewEncryptWriter.
func NewDecryptReader(r io.Reader, passphrase string) (io.Reader, error) {
	br := bufio.NewReaderSize(r, chunkSize+64)
	head := make([]byte, len(encMagic)+saltSize)
	if _, err := io.ReadFull(br, head); err != nil || string(head[:len(encMagic)]) != encMagic {
		return nil, errors.New("backup: not an encrypted k12r archive")
	}
	key, err := deriveKey(passphrase, head[len(encMagic):])
	if err != nil {
		return nil, err
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	return &decryptReader{r: br, aead: aead}, nil
}

func (d *decryptReader) Read(p []byte) (int, error) {
	for len(d.plain) == 0 {
		if d.err != nil {
			return 0, d.err
		}
		if d.done {
			return 0, io.EOF
		}
		d.next()
	}
	n := copy(p, d.plain)
	d.plain = d.plain[n:]
	return n, nil
}

func (d *decryptReader) next() {
	block := make([]byte, chunkSize+d.aead.Overhead())
	n, err := io.ReadFull(d.r, block)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		if errors.Is(err, io.EOF) {
			err = fmt.Errorf("backup: archive is truncated")
		}
		d.err = err
		return
	}
	last := n < len(block)
	if !last {
		if _, perr := d.r.Peek(1); errors.Is(perr, io.EOF) {
			last = true
		}
	}
	plain, err := d.aead.Open(nil, chunkNonce(d.counter, last), block[:n], nil)
	if err != nil {
		d.err = ErrWrongPassphrase
		return
	}
	d.counter++
	d.plain = plain
	d.done = last
}
