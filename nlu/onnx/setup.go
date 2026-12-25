package onnx

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	modelURL   = "https://huggingface.co/Qdrant/paraphrase-multilingual-MiniLM-L12-v2-onnx-Q/resolve/faf4aa4225822f3bc6376869cb1164e8e3feedd0/"
	runtimeURL = "https://github.com/microsoft/onnxruntime/releases/download/v1.32.0/"
)

// download is a file of the cache, and where it comes from.
type download struct {
	what   string
	nth    string // which one of how many
	url    string
	size   int64  // of what is at the URL
	digest string // of the same
	path   string // in the cache
	inside *member
}

// member is the only file that is kept of an archive.
type member struct{ name, digest string }

// library is ONNX Runtime for a system, by GOOS and GOARCH. In the archives for Linux and macOS, the name without a version
// is a link to these files.
var library = map[string]download{
	"linux/amd64": {
		url: runtimeURL + "onnxruntime-linux-x64-1.32.0.tgz", size: 13425244,
		digest: "sha256:bb169b7e374731730d2ae406fb39de7be4b315f413a9132efe896261c31bb503",
		inside: &member{"onnxruntime-linux-x64-1.32.0/lib/libonnxruntime.so.1.32.0", "sha256:4213d6d8c42ac4754865849cb139d31fc39127db6a326babf90bbc81a6eb52fc"},
	},
	"linux/arm64": {
		url: runtimeURL + "onnxruntime-linux-aarch64-1.32.0.tgz", size: 11167120,
		digest: "sha256:81a46251dd90da4122f4b9ceb4433f836fbc79ee1eddffca7c09033af81a1939",
		inside: &member{"onnxruntime-linux-aarch64-1.32.0/lib/libonnxruntime.so.1.32.0", "sha256:fd1db07c49cb1ad11370ef4393a405eef959fa9622fb5b2880f85d025757e719"},
	},
	"darwin/arm64": {
		url: runtimeURL + "onnxruntime-osx-arm64-1.32.0.tgz", size: 38721388,
		digest: "sha256:8ddca23f532b9d4fbb279ba9b08dab6c0ac94fdc9aec2eb44a1db7049216c043",
		inside: &member{"onnxruntime-osx-arm64-1.32.0/lib/libonnxruntime.1.32.0.dylib", "sha256:51c5a25a3dfafd74f62f403e6e0dc7881d97c0e627c703a4d9548c5677abc8fd"},
	},
	"windows/amd64": {
		url: runtimeURL + "onnxruntime-win-x64-1.32.0.zip", size: 96945131,
		digest: "sha256:aaa1d04fcf86bd31e84b90bc0cbde80e632bd0720dcc5d8ba05c4fe45c09d127",
		inside: &member{"onnxruntime-win-x64-1.32.0/lib/onnxruntime.dll", "sha256:348c3d29d6995eee37e3451825eaddb7ea7400be3afda6ca2286b12bc775f042"},
	},
}

// Downloads are the files that the cache lacks, or has wrong.
type Downloads struct {
	Dir   string // the cache
	files []download
}

// Missing says what there is to download.
func Missing() (*Downloads, error) {
	runtime, ok := library[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return nil, errNoBuild
	}
	dir, err := cache()
	if err != nil {
		return nil, err
	}
	runtime.what, runtime.path = "ONNX Runtime 1.32.0", libraryPath
	missing := &Downloads{Dir: dir}
	for _, d := range []download{
		{what: "the matching model", url: modelURL + "model_optimized.onnx", size: 235052644, digest: model.Digest, path: modelPath},
		{what: "its tokenizer", url: modelURL + "tokenizer.json", size: 17083009, digest: model.Tokenizer, path: tokenizerPath},
		runtime,
	} {
		if there, err := d.isIn(dir); err != nil {
			return nil, err
		} else if !there {
			missing.files = append(missing.files, d)
		}
	}
	return missing, nil
}

// String lists them with their sizes, or is "" when there are none.
func (d *Downloads) String() string {
	if len(d.files) == 0 {
		return ""
	}
	list, total := "", int64(0)
	for _, f := range d.files {
		list += fmt.Sprintf("  %-20s %4d MB\n", f.what, megabytes(f.size))
		total += f.size
	}
	return list + fmt.Sprintf("  %-20s %4d MB\n", "in all", megabytes(total))
}

func megabytes(size int64) int64 { return (size + 500_000) / 1_000_000 }

// Get downloads them, and says on out how it goes. Nothing else downloads.
func (d *Downloads) Get(ctx context.Context, out io.Writer) error {
	for i, f := range d.files {
		f.nth = fmt.Sprintf("%d/%d ", i+1, len(d.files))
		if err := f.get(ctx, d.Dir, out); err != nil {
			return fmt.Errorf("%s: %w", f.what, err)
		}
	}
	return nil
}

// ErrStopped is for a download that was cancelled. Those that ended before it stay.
var ErrStopped = errors.New("stopped")

var errNoBuild = fmt.Errorf("ONNX Runtime 1.32.0 has no build for %s on %s", runtime.GOOS, runtime.GOARCH)

func (d download) isIn(dir string) (bool, error) {
	want := d.digest
	if d.inside != nil {
		want = d.inside.digest
	}
	got, err := digestOf(filepath.Join(dir, d.path))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return got == want, err
}

func (d download) get(ctx context.Context, dir string, out io.Writer) error {
	path := filepath.Join(dir, d.path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Under other names until it is complete and right, so nobody opens half of it.
	whole, err := temporary(path)
	if err != nil {
		return err
	}
	defer whole.discard()
	for try := 1; ; try++ {
		if err = d.fetch(ctx, whole.File, out); err == nil {
			break
		}
		if ctx.Err() != nil {
			return ErrStopped
		}
		if try == 3 {
			return err
		}
		fmt.Fprintf(out, "  %v. Trying again\n", err)
	}
	if d.inside == nil {
		return whole.keep(path)
	}
	file, err := temporary(path)
	if err != nil {
		return err
	}
	defer file.discard()
	if err := d.extract(whole.File, file.File); err != nil {
		return fmt.Errorf("extracting %s: %w", d.inside.name, err)
	}
	return file.keep(path)
}

// fetch writes what is at the URL to a file, from its start.
func (d download) fetch(ctx context.Context, f *os.File, out io.Writer) error {
	if err := errors.Join(f.Truncate(0), rewind(f)); err != nil {
		return err
	}
	h := sha256.New()
	copyTo := func(count io.Writer) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", d.url, resp.Status)
		}
		_, err = io.Copy(io.MultiWriter(f, h, count), io.LimitReader(resp.Body, d.size+1))
		return err
	}
	var err error
	if isTerminal(out) {
		m := &meter{what: d.nth + d.what, size: d.size}
		count, stop := m.show(out)
		err = copyTo(count)
		stop(err == nil)
	} else {
		fmt.Fprintf(out, "%s, %d MB:", d.what, max(1, megabytes(d.size)))
		err = copyTo(&tenths{out: out, size: d.size})
		fmt.Fprintln(out)
	}
	if err != nil {
		return err
	}
	if got := fmt.Sprintf("sha256:%x", h.Sum(nil)); got != d.digest {
		return fmt.Errorf("%s has the digest %s, not %s", d.url, got, d.digest)
	}
	return nil
}

func (d download) extract(archive, to *os.File) error {
	from, err := d.open(archive)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(to, h), from); err != nil {
		return err
	}
	if got := fmt.Sprintf("sha256:%x", h.Sum(nil)); got != d.inside.digest {
		return fmt.Errorf("it has the digest %s, not %s", got, d.inside.digest)
	}
	return nil
}

// open finds the file in the archive.
func (d download) open(archive *os.File) (io.Reader, error) {
	if strings.HasSuffix(d.url, ".zip") {
		z, err := zip.NewReader(archive, d.size)
		if err != nil {
			return nil, err
		}
		return z.Open(d.inside.name)
	}
	if err := rewind(archive); err != nil {
		return nil, err
	}
	unzipped, err := gzip.NewReader(archive)
	if err != nil {
		return nil, err
	}
	files := tar.NewReader(unzipped)
	for {
		header, err := files.Next()
		if err != nil {
			return nil, err
		}
		if strings.TrimPrefix(header.Name, "./") == d.inside.name {
			return files, nil
		}
	}
}

func rewind(f *os.File) error {
	_, err := f.Seek(0, io.SeekStart)
	return err
}

// temp is a file that becomes another one, or nothing.
type temp struct{ *os.File }

func temporary(path string) (temp, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".answr-*")
	return temp{f}, err
}

func (t temp) keep(path string) error {
	// CreateTemp lets only its owner read the file.
	if err := errors.Join(t.Chmod(0o644), t.Close()); err != nil {
		return err
	}
	return os.Rename(t.Name(), path)
}

func (t temp) discard() {
	t.Close()
	os.Remove(t.Name())
}
