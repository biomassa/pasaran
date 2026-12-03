// Package e2ee implements the parts of Joplin's end-to-end encryption that a
// sync client needs: master key handling and the JED01 envelope with the
// KeyV1, StringKeyV1, StringV1 and FileV1 methods (AES-256-GCM with a PBKDF2
// derived key). The legacy SJCL methods are not supported.
package e2ee

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Method is a Joplin encryption method number.
type Method int

const (
	SJCL        Method = 1
	SJCL2       Method = 2
	SJCL3       Method = 3
	SJCL4       Method = 4
	SJCL1a      Method = 5
	Custom      Method = 6
	SJCL1b      Method = 7
	KeyV1       Method = 8
	FileV1      Method = 9
	StringV1    Method = 10
	StringKeyV1 Method = 11
)

const (
	keyV1Iterations  = 220000
	dataV1Iterations = 3
	keyLength        = 32
	saltLength       = 32
	ivLength         = 12

	// Chunk sizes, in the units Joplin uses when it splits the input:
	// UTF-16 code units for strings and base64 characters for files.
	stringV1ChunkSize = 65536
	fileV1ChunkSize   = 131072
)

// ErrUnsupportedMethod is returned for methods this package cannot handle.
var ErrUnsupportedMethod = errors.New("e2ee: unsupported encryption method")

// ErrNotEncrypted is returned when data does not start with a JED header.
var ErrNotEncrypted = errors.New("e2ee: data is not a JED envelope")

// result is the JSON object stored for each encrypted block. Field order
// matches what Joplin writes.
type result struct {
	Salt string `json:"salt"`
	IV   string `json:"iv"`
	CT   string `json:"ct"`
}

func deriveKey(password string, salt []byte, iterations int) ([]byte, error) {
	return pbkdf2.Key(sha512.New, password, salt, iterations, keyLength)
}

func sealRaw(password string, plain []byte, iterations int, ad []byte) (string, error) {
	salt := make([]byte, saltLength)
	iv := make([]byte, ivLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	key, err := deriveKey(password, salt, iterations)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, iv, plain, ad)
	out, err := json.Marshal(result{
		Salt: base64.StdEncoding.EncodeToString(salt),
		IV:   base64.StdEncoding.EncodeToString(iv),
		CT:   base64.StdEncoding.EncodeToString(ct),
	})
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func openRaw(password, data string, iterations int, ad []byte) ([]byte, error) {
	var r result
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return nil, fmt.Errorf("e2ee: invalid block: %w", err)
	}
	salt, err := base64.StdEncoding.DecodeString(r.Salt)
	if err != nil {
		return nil, fmt.Errorf("e2ee: invalid salt: %w", err)
	}
	iv, err := base64.StdEncoding.DecodeString(r.IV)
	if err != nil {
		return nil, fmt.Errorf("e2ee: invalid iv: %w", err)
	}
	ct, err := base64.StdEncoding.DecodeString(r.CT)
	if err != nil {
		return nil, fmt.Errorf("e2ee: invalid ciphertext: %w", err)
	}
	key, err := deriveKey(password, salt, iterations)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, iv, ct, ad)
	if err != nil {
		return nil, errors.New("e2ee: decryption failed (wrong key or corrupted data)")
	}
	return plain, nil
}

// utf16le encodes code units as little-endian bytes, like Node's 'utf16le'.
func utf16le(units []uint16) []byte {
	b := make([]byte, 2*len(units))
	for i, u := range units {
		b[2*i] = byte(u)
		b[2*i+1] = byte(u >> 8)
	}
	return b
}

func fromUTF16le(b []byte) []uint16 {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return units
}

// EncryptBlock encrypts one block of plaintext with the given method. For
// string methods, plain holds UTF-16 code units encoded as UTF-16LE bytes;
// for KeyV1 and FileV1 it holds raw bytes.
func encryptBlock(m Method, key string, plain []byte) (string, error) {
	switch m {
	case KeyV1:
		return sealRaw(key, plain, keyV1Iterations, nil)
	case StringKeyV1:
		return sealRaw(key, plain, keyV1Iterations, []byte{byte(StringKeyV1)})
	case StringV1, FileV1:
		return sealRaw(key, plain, dataV1Iterations, nil)
	}
	return "", fmt.Errorf("%w: %d", ErrUnsupportedMethod, m)
}

func decryptBlock(m Method, key, data string) ([]byte, error) {
	switch m {
	case KeyV1:
		return openRaw(key, data, keyV1Iterations, nil)
	case StringKeyV1:
		return openRaw(key, data, keyV1Iterations, []byte{byte(StringKeyV1)})
	case StringV1, FileV1:
		return openRaw(key, data, dataV1Iterations, nil)
	}
	return nil, fmt.Errorf("%w: %d", ErrUnsupportedMethod, m)
}

// Header is the decoded JED01 header.
type Header struct {
	Method      Method
	MasterKeyID string
}

var hexID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func encodeHeader(h Header) (string, error) {
	if !hexID.MatchString(h.MasterKeyID) {
		return "", fmt.Errorf("e2ee: invalid master key id %q", h.MasterKeyID)
	}
	md := fmt.Sprintf("%02x%s", int(h.Method), h.MasterKeyID)
	return fmt.Sprintf("JED01%06x%s", len(md), md), nil
}

// IsEncrypted reports whether s starts with a JED header identifier.
func IsEncrypted(s string) bool {
	return len(s) >= 5 && s[:3] == "JED" && isDigit(s[3]) && isDigit(s[4])
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// DecodeHeader parses the header and returns it with the remaining data.
func DecodeHeader(s string) (Header, string, error) {
	if !IsEncrypted(s) {
		return Header{}, "", ErrNotEncrypted
	}
	if s[3:5] != "01" {
		return Header{}, "", fmt.Errorf("e2ee: unknown header version %q", s[3:5])
	}
	if len(s) < 11 {
		return Header{}, "", errors.New("e2ee: truncated header")
	}
	size, err := strconv.ParseUint(s[5:11], 16, 32)
	if err != nil || size < 34 || len(s) < 11+int(size) {
		return Header{}, "", fmt.Errorf("e2ee: invalid header size %q", s[5:11])
	}
	md := s[11 : 11+size]
	method, err := strconv.ParseUint(md[:2], 16, 8)
	if err != nil {
		return Header{}, "", fmt.Errorf("e2ee: invalid method %q", md[:2])
	}
	return Header{Method: Method(method), MasterKeyID: md[2:34]}, s[11+size:], nil
}

// chunks splits the body into its length-prefixed blocks.
func chunks(body string) ([]string, error) {
	var out []string
	for len(body) > 0 {
		if len(body) < 6 {
			return nil, fmt.Errorf("e2ee: invalid block size %q", body)
		}
		n, err := strconv.ParseUint(body[:6], 16, 32)
		if err != nil {
			return nil, fmt.Errorf("e2ee: invalid block size %q", body[:6])
		}
		body = body[6:]
		if n == 0 {
			continue
		}
		if uint64(len(body)) < n {
			return nil, errors.New("e2ee: truncated block")
		}
		out = append(out, body[:n])
		body = body[n:]
	}
	return out, nil
}

func appendBlock(sb *strings.Builder, enc string) {
	fmt.Fprintf(sb, "%06x", len(enc))
	sb.WriteString(enc)
}

// Keys holds decrypted master keys by id.
type Keys struct {
	plain    map[string]string
	ActiveID string
}

// NewKeys returns an empty key ring.
func NewKeys() *Keys { return &Keys{plain: map[string]string{}} }

// Add stores a decrypted master key (its hex plaintext).
func (k *Keys) Add(id, plainHex string) { k.plain[id] = plainHex }

// Has reports whether the key with the given id is loaded.
func (k *Keys) Has(id string) bool { _, ok := k.plain[id]; return ok }

func (k *Keys) get(id string) (string, error) {
	p, ok := k.plain[id]
	if !ok {
		return "", fmt.Errorf("e2ee: master key %s is not loaded", id)
	}
	return p, nil
}

func (k *Keys) active() (string, string, error) {
	if k.ActiveID == "" {
		return "", "", errors.New("e2ee: no active master key")
	}
	p, err := k.get(k.ActiveID)
	return k.ActiveID, p, err
}

// EncryptString encrypts s with StringV1 and the active master key.
func (k *Keys) EncryptString(s string) (string, error) {
	id, key, err := k.active()
	if err != nil {
		return "", err
	}
	h, err := encodeHeader(Header{Method: StringV1, MasterKeyID: id})
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString(h)
	units := utf16.Encode([]rune(s))
	for len(units) > 0 {
		n := min(stringV1ChunkSize, len(units))
		enc, err := encryptBlock(StringV1, key, utf16le(units[:n]))
		if err != nil {
			return "", err
		}
		appendBlock(&sb, enc)
		units = units[n:]
	}
	return sb.String(), nil
}

// DecryptString decrypts a JED envelope that holds a string.
func (k *Keys) DecryptString(s string) (string, error) {
	h, body, err := DecodeHeader(s)
	if err != nil {
		return "", err
	}
	if h.Method != StringV1 && h.Method != StringKeyV1 {
		return "", fmt.Errorf("%w for strings: %d", ErrUnsupportedMethod, h.Method)
	}
	key, err := k.get(h.MasterKeyID)
	if err != nil {
		return "", err
	}
	blocks, err := chunks(body)
	if err != nil {
		return "", err
	}
	var units []uint16
	for _, b := range blocks {
		p, err := decryptBlock(h.Method, key, b)
		if err != nil {
			return "", err
		}
		units = append(units, fromUTF16le(p)...)
	}
	// Decode all units at once so surrogate pairs split across blocks join.
	return string(utf16.Decode(units)), nil
}

// fileChunkBytes is the number of raw bytes in one FileV1 block: Joplin reads
// the file as base64 in chunks of fileV1ChunkSize characters, which is a
// multiple of 4, so every block is a whole number of bytes.
const fileChunkBytes = fileV1ChunkSize / 4 * 3

// EncryptBytes encrypts file content with FileV1 and the active master key.
func (k *Keys) EncryptBytes(data []byte) (string, error) {
	id, key, err := k.active()
	if err != nil {
		return "", err
	}
	h, err := encodeHeader(Header{Method: FileV1, MasterKeyID: id})
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString(h)
	for len(data) > 0 {
		n := min(fileChunkBytes, len(data))
		enc, err := encryptBlock(FileV1, key, data[:n])
		if err != nil {
			return "", err
		}
		appendBlock(&sb, enc)
		data = data[n:]
	}
	return sb.String(), nil
}

// DecryptBytes decrypts a JED envelope that holds file content.
func (k *Keys) DecryptBytes(s string) ([]byte, error) {
	h, body, err := DecodeHeader(s)
	if err != nil {
		return nil, err
	}
	if h.Method != FileV1 {
		return nil, fmt.Errorf("%w for files: %d", ErrUnsupportedMethod, h.Method)
	}
	key, err := k.get(h.MasterKeyID)
	if err != nil {
		return nil, err
	}
	blocks, err := chunks(body)
	if err != nil {
		return nil, err
	}
	var out []byte
	for _, b := range blocks {
		p, err := decryptBlock(FileV1, key, b)
		if err != nil {
			return nil, err
		}
		out = append(out, p...)
	}
	return out, nil
}

// MasterKey is a master key entry as stored in info.json.
type MasterKey struct {
	ID                string `json:"id"`
	CreatedTime       int64  `json:"created_time"`
	UpdatedTime       int64  `json:"updated_time"`
	SourceApplication string `json:"source_application"`
	EncryptionMethod  Method `json:"encryption_method"`
	Checksum          string `json:"checksum"`
	Content           string `json:"content"`
}

var hexContent = regexp.MustCompile(`^[0-9a-fA-F]+$`)

// DecryptMasterKey returns the hex plaintext of a master key.
func DecryptMasterKey(encryptionMethod Method, content, password string) (string, error) {
	var plain string
	switch encryptionMethod {
	case KeyV1:
		b, err := decryptBlock(KeyV1, password, content)
		if err != nil {
			return "", err
		}
		plain = hex.EncodeToString(b)
	case StringKeyV1:
		b, err := decryptBlock(StringKeyV1, password, content)
		if err != nil {
			return "", err
		}
		plain = string(utf16.Decode(fromUTF16le(b)))
	default:
		return "", fmt.Errorf("%w for master keys: %d", ErrUnsupportedMethod, encryptionMethod)
	}
	if !hexContent.MatchString(plain) {
		return "", errors.New("e2ee: master key did not decrypt to hexadecimal data")
	}
	return plain, nil
}

// NewMasterKeyContent generates 256 random bytes and encrypts them with
// KeyV1 under password. It returns the hex plaintext and the content string.
func NewMasterKeyContent(password string) (plainHex, content string, err error) {
	b := make([]byte, 256)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	content, err = encryptBlock(KeyV1, password, b)
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(b), content, nil
}
