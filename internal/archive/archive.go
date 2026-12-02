package archive

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Source struct {
	Name     string
	Data     []byte
	FilePath string
	Mode     int64
}

type EntryDigest struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Digests struct {
	SHA256  string                 `json:"sha256"`
	Entries map[string]EntryDigest `json:"entries"`
}

func Write(sources []Source, outPath string) (*Digests, error) {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return nil, err
	}
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	whole := sha256.New()
	digests := &Digests{Entries: map[string]EntryDigest{}}

	gzipWriter := gzip.NewWriter(io.MultiWriter(out, whole))
	tarWriter := tar.NewWriter(gzipWriter)

	for _, source := range sources {
		info, err := os.Stat(source.FilePath)
		size := int64(len(source.Data))
		mode := source.Mode
		mtime := int64(0)
		if source.Data == nil {
			if err != nil {
				closeAll(tarWriter, gzipWriter, out)
				return nil, err
			}
			size = info.Size()
			mtime = info.ModTime().Unix()
		}
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{
			Name:     normalizeName(source.Name),
			Mode:     mode,
			Size:     size,
			ModTime:  time.Unix(mtime, 0),
			Typeflag: tar.TypeReg,
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			closeAll(tarWriter, gzipWriter, out)
			return nil, err
		}
		hash := sha256.New()
		if source.Data != nil {
			hash.Write(source.Data)
			if _, err := tarWriter.Write(source.Data); err != nil {
				closeAll(tarWriter, gzipWriter, out)
				return nil, err
			}
		} else {
			file, err := os.Open(source.FilePath)
			if err != nil {
				closeAll(tarWriter, gzipWriter, out)
				return nil, err
			}
			written, copyErr := io.Copy(io.MultiWriter(tarWriter, hash), file)
			file.Close()
			if copyErr != nil {
				closeAll(tarWriter, gzipWriter, out)
				return nil, copyErr
			}
			if written != size {
				closeAll(tarWriter, gzipWriter, out)
				return nil, fmt.Errorf("archive entry size changed while reading: %s", source.Name)
			}
		}
		digests.Entries[normalizeName(source.Name)] = EntryDigest{Size: size, SHA256: hex.EncodeToString(hash.Sum(nil))}
	}

	if err := tarWriter.Close(); err != nil {
		closeAll(nil, gzipWriter, out)
		return nil, err
	}
	if err := gzipWriter.Close(); err != nil {
		out.Close()
		return nil, err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return nil, err
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	digests.SHA256 = hex.EncodeToString(whole.Sum(nil))
	return digests, nil
}

func closeAll(tw *tar.Writer, gw *gzip.Writer, out *os.File) {
	if tw != nil {
		tw.Close()
	}
	gw.Close()
	out.Close()
}

func Extract(archivePath, destination string, filter func(string) bool) (*Digests, []string, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return nil, nil, err
	}
	defer gzipReader.Close()
	reader := tar.NewReader(gzipReader)
	digests := &Digests{Entries: map[string]EntryDigest{}}
	var skipped []string
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		name := normalizeName(header.Name)
		target, err := SafeJoin(destination, name)
		if err != nil {
			return nil, nil, err
		}
		if filter != nil && !filter(name) {
			skipped = append(skipped, name)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return nil, nil, err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, nil, err
		}
		hash := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(out, hash), reader)
		closeErr := out.Close()
		if copyErr != nil {
			return nil, nil, copyErr
		}
		if closeErr != nil {
			return nil, nil, closeErr
		}
		digests.Entries[name] = EntryDigest{Size: written, SHA256: hex.EncodeToString(hash.Sum(nil))}
	}
	return digests, skipped, nil
}

func SafeJoin(destination, name string) (string, error) {
	clean := filepath.Clean(name)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("archive entry escapes destination: %s", name)
	}
	target := filepath.Join(destination, clean)
	root, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if absolute != root && !strings.HasPrefix(absolute, root+string(filepath.Separator)) {
		return "", fmt.Errorf("archive entry escapes destination: %s", name)
	}
	return target, nil
}

func normalizeName(name string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean(name)), "./")
}

func FileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
