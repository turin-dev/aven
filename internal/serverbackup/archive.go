package serverbackup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/turin-dev/aven/internal/platform"
)

const (
	manifestName = "manifest.json"
	maxManifest  = 1 << 20

	fileMasterKey  = "master.key"
	fileSessionKey = "session.key"
	fileAgentKey   = "agent-ca.key"
	fileAgentCert  = "agent-ca.crt"
	fileWakeKey    = "wake.key" // Windows에만 있다
	fileEnv        = "aven.env"
)

// archiveNames는 아카이브에 들어갈 수 있는 이름 전부다. 복원은 이 밖의 이름을 거부하므로 경로 조작이 끼어들 수 없다.
var archiveNames = []string{platform.DBName, fileMasterKey, fileSessionKey, fileAgentKey, fileAgentCert, fileWakeKey, fileEnv}

// ManifestFile은 아카이브의 파일 하나다.
type ManifestFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest는 암호화된 본문의 첫 항목이다.
type Manifest struct {
	CreatedAt     time.Time      `json:"created_at"`
	AvenVersion   string         `json:"aven_version"`
	Hostname      string         `json:"hostname"`
	SchemaVersion int            `json:"schema_version"`
	MasterKeyID   string         `json:"master_key_id"`
	Files         []ManifestFile `json:"files"`
}

func (m *Manifest) names() []string {
	out := make([]string, 0, len(m.Files))
	for _, f := range m.Files {
		out = append(out, f.Name)
	}
	return out
}

func hashFile(path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return n, hex.EncodeToString(h.Sum(nil)), err
}

// writeBody는 dir의 names를 tar.gz로 w에 쓴다. manifest의 Files를 채운다.
func writeBody(w io.Writer, dir string, names []string, m *Manifest) error {
	m.Files = nil
	for _, name := range names {
		size, sum, err := hashFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		m.Files = append(m.Files, ManifestFile{name, size, sum})
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: manifestName, Mode: 0o600, Size: int64(len(raw)), ModTime: m.CreatedAt}); err != nil {
		return err
	}
	if _, err := tw.Write(raw); err != nil {
		return err
	}
	for _, mf := range m.Files {
		if err := addFile(tw, filepath.Join(dir, mf.Name), mf, m.CreatedAt); err != nil {
			return fmt.Errorf("%s: %w", mf.Name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func addFile(tw *tar.Writer, path string, mf ManifestFile, at time.Time) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := tw.WriteHeader(&tar.Header{Name: mf.Name, Mode: 0o600, Size: mf.Size, ModTime: at}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// readBody는 본문을 dir에 0600으로 풀고 manifest와 대조한다. 본문을 끝까지 읽으므로 잘린 파일도 여기서 드러난다.
func readBody(r io.Reader, dir string) (*Manifest, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, damaged(err)
	}
	tr := tar.NewReader(gz)
	hd, err := tr.Next()
	if err != nil {
		return nil, damaged(err)
	}
	if hd.Name != manifestName || hd.Size > maxManifest {
		return nil, ErrDamaged
	}
	raw, err := io.ReadAll(tr)
	if err != nil {
		return nil, damaged(err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, ErrDamaged
	}
	for i, mf := range m.Files {
		if !slices.Contains(archiveNames, mf.Name) || slices.Contains(m.names()[:i], mf.Name) {
			return nil, fmt.Errorf("%w: unexpected file %q", ErrDamaged, mf.Name)
		}
		hd, err := tr.Next()
		if err != nil {
			return nil, damaged(err)
		}
		if hd.Name != mf.Name || hd.Typeflag != tar.TypeReg || hd.Size != mf.Size {
			return nil, fmt.Errorf("%w: %s does not match the manifest", ErrDamaged, mf.Name)
		}
		if err := extractFile(tr, filepath.Join(dir, mf.Name), mf); err != nil {
			return nil, err
		}
	}
	if _, err := tr.Next(); err != io.EOF {
		return nil, ErrDamaged
	}
	// tar 끝 표시 뒤까지 읽어 gzip CRC와 마지막 암호 조각을 확인한다.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, damaged(err)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, damaged(err)
	}
	if !slices.Contains(m.names(), platform.DBName) {
		return nil, fmt.Errorf("%w: it has no %s", ErrDamaged, platform.DBName)
	}
	return &m, nil
}

func extractFile(r io.Reader, path string, mf ManifestFile) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), r)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return damaged(err)
	}
	if hex.EncodeToString(h.Sum(nil)) != mf.SHA256 {
		return fmt.Errorf("%w: %s has a different checksum", ErrDamaged, mf.Name)
	}
	return nil
}

// damaged는 형식 오류를 ErrDamaged로 바꾼다. 디스크나 네트워크 오류는 원인을 그대로 보여 준다.
func damaged(err error) error {
	if errors.Is(err, ErrDamaged) {
		return err
	}
	return fmt.Errorf("read the backup: %w", err)
}
