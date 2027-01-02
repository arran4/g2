package g2

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"fmt"
	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/blake2s"
	"golang.org/x/crypto/ripemd160" //nolint:staticcheck
	"hash"
	"io"
	"log"
	"net/http"
	"time"
)

const (
	HashBlake2b  = "BLAKE2B"
	HashBlake2s  = "BLAKE2S"
	HashMd5      = "MD5"
	HashRmd160   = "RMD160"
	HashSha1     = "SHA1"
	HashSha256   = "SHA256"
	HashSha3_256 = "SHA3_256"
	HashSha3_512 = "SHA3_512"
	HashSha512   = "SHA512"
)

var AllHashes = []string{
	HashBlake2b,
	HashBlake2s,
	HashMd5,
	HashRmd160,
	HashSha1,
	HashSha256,
	HashSha3_256,
	HashSha3_512,
	HashSha512,
}

type DownloadProgress struct {
	Resp      *http.Response
	TotalSize *int64
	Size      int
	Tick      time.Time
	Start     time.Time
}

func (d *DownloadProgress) Write(p []byte) (n int, err error) {
	if d.Size == 0 {
		if d.Resp != nil && d.Resp.ContentLength > 0 {
			d.TotalSize = &d.Resp.ContentLength
		}
		d.Start = time.Now()
	}
	total := "unknown"
	estimate := "unknown"
	percent := "unknown%"
	t := time.Now()
	duration := t.Sub(d.Start)
	d.Size += len(p)
	if t.Sub(d.Tick) > 5*time.Second {
		d.Tick = t
		if d.TotalSize != nil {
			percent = fmt.Sprintf("%03d%%", int(100*(float64(d.Size)/float64(*d.TotalSize))))
			total = fmt.Sprintf("%d kb", *d.TotalSize/1024)
			secs := duration / time.Second
			if secs > 0 {
				bytesPerSec := d.Size / int(secs)
				if bytesPerSec > 0 {
					estimate = (time.Duration(int(*d.TotalSize)/bytesPerSec) * time.Second).String()
				}
			}
		}
		log.Printf("%s %d kb / %s (%s / %s)", percent, d.Size/1024, total, duration, estimate)
	}
	return len(p), nil
}

type Checksums struct {
	Size   int64
	Hashes map[string]string
}

// newManifestHasher constructs a checksum hash for a Gentoo Manifest algorithm.
func newManifestHasher(algorithm string) (hash.Hash, error) {
	switch algorithm {
	case HashBlake2b:
		return blake2b.New512(nil)
	case HashBlake2s:
		return blake2s.New256(nil)
	case HashMd5:
		return md5.New(), nil
	case HashRmd160:
		return ripemd160.New(), nil //nolint:staticcheck
	case HashSha1:
		return sha1.New(), nil
	case HashSha256:
		return sha256.New(), nil
	case HashSha3_256:
		return sha3.New256(), nil //nolint:govet
	case HashSha3_512:
		return sha3.New512(), nil //nolint:govet
	case HashSha512:
		return sha512.New(), nil
	default:
		return nil, fmt.Errorf("unsupported Manifest hash %s", algorithm)
	}
}

// ChecksumReader streams bytes once through all requested Manifest hashers.
func ChecksumReader(r io.Reader, hashes []string) (*Checksums, error) {
	if len(hashes) == 0 {
		return nil, fmt.Errorf("at least one Manifest hash is required")
	}
	writers := make([]io.Writer, 0, len(hashes))
	hashers := make(map[string]hash.Hash)
	for _, algorithm := range hashes {
		h, err := newManifestHasher(algorithm)
		if err != nil {
			return nil, err
		}
		writers = append(writers, h)
		hashers[algorithm] = h
	}
	size, err := io.Copy(io.MultiWriter(writers...), r)
	if err != nil {
		return nil, err
	}
	checksums := &Checksums{Size: size, Hashes: make(map[string]string)}
	for name, h := range hashers {
		checksums.Hashes[name] = fmt.Sprintf("%x", h.Sum(nil))
	}
	return checksums, nil
}

func DownloadAndChecksum(url string, hashes []string) (*Checksums, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer func(Body io.ReadCloser) {
		err := Body.Close()
		if err != nil {
			log.Printf("Closing HTTP error - likely incomplete data: %s", err)
		}
	}(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bad status: %s", resp.Status)
	}

	writers := []io.Writer{&DownloadProgress{Resp: resp}}
	hashers := make(map[string]hash.Hash)

	for _, algorithm := range hashes {
		if ExpectedHashHexLength(algorithm) == 0 {
			continue
		}
		h, err := newManifestHasher(algorithm)
		if err != nil {
			return nil, err
		}
		writers = append(writers, h)
		hashers[algorithm] = h
	}

	multiWriter := io.MultiWriter(writers...)

	sizeCh := make(chan int64)
	errCh := make(chan error)

	go func() {
		defer close(sizeCh)
		defer close(errCh)

		size, err := io.Copy(multiWriter, resp.Body)
		if err != nil {
			errCh <- err
			return
		}

		sizeCh <- size
	}()
	var size int64
	select {
	case size = <-sizeCh:
	case err = <-errCh:
	}
	if err != nil {
		return nil, err
	}

	checksums := &Checksums{
		Size:   size,
		Hashes: make(map[string]string),
	}

	for k, h := range hashers {
		checksums.Hashes[k] = fmt.Sprintf("%x", h.Sum(nil))
	}

	return checksums, nil
}
