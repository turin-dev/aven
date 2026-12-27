// Package serverbackup은 제어 평면(aven.db, 마스터 키, agent CA 등)의 암호화된 원격 백업과 오프라인 복원이다.
//
// 아카이브 파일(.avenbak)은 이렇게 생겼다.
//
//	"AVENBAK1" | uint32(머리말 길이) | 머리말 JSON | AES-256-GCM 조각들
//
// 본문은 파일마다 새로 뽑은 데이터 키로 암호화한 tar.gz다. 데이터 키는 둘 중 하나로 감싼다.
//   - passphrase: owner가 정한 복구 암호에서 Argon2id로 만든 키. 이때만 master.key를 아카이브에 넣는다.
//   - master_key: 서버의 master.key에서 만든 키. master.key는 넣지 않으므로 owner가 따로 보관해야 복원할 수 있다.
//
// 어느 쪽이든 agent CA 개인 키나 DB 내용이 평문으로 저장소에 올라가지 않는다.
package serverbackup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/turin-dev/aven/internal/secret"
)

const (
	ModePassphrase = "passphrase"
	ModeMasterKey  = "master_key"

	magic         = "AVENBAK1"
	formatVersion = 1
	maxHeader     = 64 << 10
	chunkSize     = 64 << 10

	// MinPassphrase는 복구 암호의 최소 글자 수다. 아카이브를 가진 사람은 오프라인으로 얼마든지 대입해 볼 수 있다.
	MinPassphrase = 12
	maxPassphrase = 1024
)

var (
	ErrNotArchive      = errors.New("this file is not an Aven server backup")
	ErrDamaged         = errors.New("the backup is damaged or incomplete")
	ErrWrongPassphrase = errors.New("the recovery passphrase does not open this backup")
	ErrNeedPassphrase  = errors.New("this backup needs its recovery passphrase")
	ErrNeedMasterKey   = errors.New("this backup needs the master.key of the server that made it")
	ErrWrongMasterKey  = errors.New("this master.key does not belong to the backup")
)

// KDF는 복구 암호에서 키를 만드는 방법이다. 아카이브 머리말에 그대로 들어가 암호만 있으면 복원할 수 있다.
type KDF struct {
	Name      string `json:"name"` // argon2id
	Time      uint32 `json:"time"`
	MemoryKiB uint32 `json:"memory_kib"`
	Threads   uint8  `json:"threads"`
	Salt      []byte `json:"salt"`
}

// newKDF는 RFC 9106이 메모리가 넉넉하지 않은 환경에 권하는 값(t=3, 64MiB, p=4)이다.
func newKDF() (*KDF, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return &KDF{Name: "argon2id", Time: 3, MemoryKiB: 64 << 10, Threads: 4, Salt: salt}, nil
}

// derive는 키를 만든다. 매개변수는 인증 전의 머리말에서 오므로 범위를 확인한다(메모리를 다 쓰게 하는 파일 방지).
func (k *KDF) derive(passphrase string) ([]byte, error) {
	if k == nil || k.Name != "argon2id" || len(k.Salt) < 16 || len(k.Salt) > 64 || k.Time < 1 || k.Time > 16 || k.MemoryKiB < 8<<10 || k.MemoryKiB > 1<<20 || k.Threads < 1 {
		return nil, fmt.Errorf("%w: unsupported key derivation settings", ErrDamaged)
	}
	return argon2.IDKey([]byte(passphrase), k.Salt, k.Time, k.MemoryKiB, k.Threads, 32), nil
}

// ValidPassphrase는 새로 정하는 복구 암호를 확인한다.
func ValidPassphrase(p string) error {
	if n := utf8.RuneCountInString(p); n < MinPassphrase || len(p) > maxPassphrase || !utf8.ValidString(p) {
		return fmt.Errorf("복구 암호는 %d자 이상이어야 합니다", MinPassphrase)
	}
	if strings.ContainsAny(p, "\r\n") || strings.TrimSpace(p) != p {
		return errors.New("복구 암호에는 줄바꿈이나 앞뒤 공백을 쓸 수 없습니다")
	}
	return nil
}

// MasterKeyID는 마스터 키를 구별하는 짧은 지문이다. 키의 HMAC이라 키를 드러내지 않는다.
func MasterKeyID(b *secret.Box) string {
	return hex.EncodeToString(b.MAC("server-backup:key-id:v1"))[:16]
}

func masterKEK(b *secret.Box, salt []byte) []byte {
	return b.MAC("server-backup:kek:v1:" + base64.StdEncoding.EncodeToString(salt))
}

// Header는 아카이브 앞의 평문 머리말이다. 비밀은 없고, 본문 조각의 추가 인증 데이터라 고치면 복호화가 실패한다.
type Header struct {
	Version     int       `json:"version"`
	KeyMode     string    `json:"key_mode"`
	KDF         *KDF      `json:"kdf,omitempty"`
	Salt        []byte    `json:"salt,omitempty"` // master_key 방식
	WrappedKey  []byte    `json:"wrapped_key"`
	MasterKeyID string    `json:"master_key_id"`
	CreatedAt   time.Time `json:"created_at"`
	AvenVersion string    `json:"aven_version"`
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func wrapAAD(h *Header) []byte { return []byte(magic + ":" + h.KeyMode + ":" + h.MasterKeyID) }

func (h *Header) wrap(kek, dataKey []byte) error {
	g, err := newGCM(kek)
	if err != nil {
		return err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	h.WrappedKey = g.Seal(nonce, nonce, dataKey, wrapAAD(h))
	return nil
}

func (h *Header) unwrap(kek []byte) ([]byte, error) {
	g, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	if len(h.WrappedKey) < g.NonceSize() {
		return nil, ErrDamaged
	}
	n := g.NonceSize()
	return g.Open(nil, h.WrappedKey[:n], h.WrappedKey[n:], wrapAAD(h))
}

// sealer는 평문을 조각으로 나눠 암호화한다. 데이터 키를 파일마다 새로 뽑으므로 nonce는 조각 번호면 된다.
// 마지막 조각에는 표시를 넣어 잘린 파일을 알아챈다.
type sealer struct {
	w   io.Writer
	g   cipher.AEAD
	aad []byte
	buf []byte
	n   uint64
}

func chunkNonce(n uint64, last bool) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[3:], n)
	if last {
		b[11] = 1
	}
	return b
}

// newSealer는 머리말을 쓰고 본문 writer를 돌려준다. Close가 마지막 조각을 쓴다(w는 닫지 않는다).
func newSealer(w io.Writer, h *Header, kek []byte) (*sealer, error) {
	dataKey := make([]byte, 32)
	if _, err := rand.Read(dataKey); err != nil {
		return nil, err
	}
	if err := h.wrap(kek, dataKey); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxHeader {
		return nil, errors.New("backup header is too large")
	}
	head := binary.BigEndian.AppendUint32([]byte(magic), uint32(len(raw)))
	head = append(head, raw...)
	if _, err := w.Write(head); err != nil {
		return nil, err
	}
	g, err := newGCM(dataKey)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(head)
	return &sealer{w: w, g: g, aad: sum[:], buf: make([]byte, 0, chunkSize)}, nil
}

func (s *sealer) flush(last bool) error {
	_, err := s.w.Write(s.g.Seal(nil, chunkNonce(s.n, last), s.buf, s.aad))
	s.n++
	s.buf = s.buf[:0]
	return err
}

func (s *sealer) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		if len(s.buf) == chunkSize { // 뒤에 데이터가 더 있을 때만 내보낸다: 마지막 조각은 Close가 표시해 쓴다
			if err := s.flush(false); err != nil {
				return total - len(p), err
			}
		}
		n := min(chunkSize-len(s.buf), len(p))
		s.buf = append(s.buf, p[:n]...)
		p = p[n:]
	}
	return total, nil
}

func (s *sealer) Close() error { return s.flush(true) }

// opener는 sealer의 역이다. 인증된 평문만 돌려주고, 마지막 표시가 없이 끝나거나 뒤에 더 있으면 ErrDamaged다.
type opener struct {
	r    io.Reader
	g    cipher.AEAD
	aad  []byte
	in   []byte
	have int // in에 읽어 둔 바이트(다음 조각의 첫 바이트)
	out  []byte
	n    uint64
	done bool
}

func (o *opener) Read(p []byte) (int, error) {
	for len(o.out) == 0 {
		if o.done {
			return 0, io.EOF
		}
		if err := o.next(); err != nil {
			return 0, err
		}
	}
	n := copy(p, o.out)
	o.out = o.out[n:]
	return n, nil
}

// next는 조각 하나와 그다음 1바이트까지 읽는다. 그 1바이트가 없으면 마지막 조각이다.
func (o *opener) next() error {
	full := chunkSize + o.g.Overhead()
	if o.in == nil {
		o.in = make([]byte, full+1)
	}
	n, err := io.ReadFull(o.r, o.in[o.have:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	size, last := o.have+n, err != nil
	if !last {
		size = full
	}
	pt, err := o.g.Open(nil, chunkNonce(o.n, last), o.in[:size], o.aad)
	if err != nil {
		return ErrDamaged
	}
	o.n++
	o.out, o.done = pt, last
	if !last {
		o.in[0], o.have = o.in[full], 1
	}
	return nil
}

// readHeader는 머리말과, 본문을 여는 데 쓰는 머리말 해시를 돌려준다.
func readHeader(r io.Reader) (*Header, []byte, error) {
	fixed := make([]byte, len(magic)+4)
	if _, err := io.ReadFull(r, fixed); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, nil, ErrNotArchive
		}
		return nil, nil, err
	}
	if !bytes.HasPrefix(fixed, []byte(magic)) {
		return nil, nil, ErrNotArchive
	}
	n := binary.BigEndian.Uint32(fixed[len(magic):])
	if n == 0 || n > maxHeader {
		return nil, nil, ErrDamaged
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(r, raw); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, nil, ErrDamaged
		}
		return nil, nil, err
	}
	var h Header
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, nil, ErrDamaged
	}
	if h.Version != formatVersion {
		return nil, nil, fmt.Errorf("backup format %d is not supported by this aven-server; use a newer version", h.Version)
	}
	sum := sha256.New()
	sum.Write(fixed)
	sum.Write(raw)
	return &h, sum.Sum(nil), nil
}

// Keys는 아카이브를 여는 데 쓰는 것이다. 방식에 맞는 하나만 있으면 된다.
type Keys struct {
	Passphrase string
	MasterKey  *MasterKey
}

// MasterKey는 파일에서 읽은 마스터 키다(LoadMasterKey).
type MasterKey struct {
	box *secret.Box
	raw []byte // 파일 내용 그대로
}

// ID는 이 키의 지문이다.
func (k *MasterKey) ID() string { return MasterKeyID(k.box) }

// openBody는 머리말의 방식에 맞는 키로 본문 reader를 만든다.
func openBody(r io.Reader, h *Header, aad []byte, k Keys) (io.Reader, error) {
	var kek []byte
	var wrong error
	switch h.KeyMode {
	case ModePassphrase:
		if k.Passphrase == "" {
			return nil, ErrNeedPassphrase
		}
		var err error
		if kek, err = h.KDF.derive(k.Passphrase); err != nil {
			return nil, err
		}
		wrong = ErrWrongPassphrase
	case ModeMasterKey:
		if k.MasterKey == nil {
			return nil, fmt.Errorf("%w (key ID %s)", ErrNeedMasterKey, h.MasterKeyID)
		}
		if id := k.MasterKey.ID(); id != h.MasterKeyID {
			return nil, fmt.Errorf("%w: its key ID is %s, the backup needs %s", ErrWrongMasterKey, id, h.MasterKeyID)
		}
		kek, wrong = masterKEK(k.MasterKey.box, h.Salt), ErrDamaged
	default:
		return nil, fmt.Errorf("%w: unknown key mode %q", ErrDamaged, h.KeyMode)
	}
	dataKey, err := h.unwrap(kek)
	if err != nil {
		return nil, wrong
	}
	g, err := newGCM(dataKey)
	if err != nil {
		return nil, ErrDamaged
	}
	return &opener{r: r, g: g, aad: aad}, nil
}
