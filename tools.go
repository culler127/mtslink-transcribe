package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Пин на релизные статические сборки ffmpeg 9.1, не на snapshot.
// https://ffmpeg.martin-riedl.de/
var ffmpegPins = map[string][2]string{
	"darwin/arm64": {
		"https://ffmpeg.martin-riedl.de/download/macos/arm64/1795207104_9.1/ffmpeg.zip",
		"https://ffmpeg.martin-riedl.de/download/macos/arm64/1795207104_9.1/ffprobe.zip",
	},
	"darwin/amd64": {
		"https://ffmpeg.martin-riedl.de/download/macos/amd64/1795212433_9.1/ffmpeg.zip",
		"https://ffmpeg.martin-riedl.de/download/macos/amd64/1795212433_9.1/ffprobe.zip",
	},
	"linux/amd64": {
		"https://ffmpeg.martin-riedl.de/download/linux/amd64/1795205506_9.1/ffmpeg.zip",
		"https://ffmpeg.martin-riedl.de/download/linux/amd64/1795205506_9.1/ffprobe.zip",
	},
	"linux/arm64": {
		"https://ffmpeg.martin-riedl.de/download/linux/arm64/1795204341_9.1/ffmpeg.zip",
		"https://ffmpeg.martin-riedl.de/download/linux/arm64/1795204341_9.1/ffprobe.zip",
	},
}

const (
	breezeURL  = "https://huggingface.co/shdennlin/breeze-asr-25-ggml/resolve/main/ggml-breeze-asr-25-q5_k.bin"
	breezeSHA  = "37d2574613cc92c38e54cca156fab132e83fa10ce79c32e6fbe393f4b52912d9"
	breezeSize = 1080732091
)

func ensureModel(ctx context.Context, path string) error {
	if st, err := os.Stat(path); err == nil && st.Size() == breezeSize {
		return nil
	}
	for _, old := range oldModelPaths(filepath.Base(path)) {
		st, err := os.Stat(old)
		if err != nil || st.Size() != breezeSize || old == path {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if os.Rename(old, path) == nil {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "качаю модель Breeze-ASR-25\n")
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(tmp)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, breezeURL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("модель: %d", resp.StatusCode)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), resp.Body)
	if err != nil {
		return err
	}
	if n != breezeSize || hex.EncodeToString(h.Sum(nil)) != breezeSHA {
		return fmt.Errorf("модель: размер или sha256 не сошёлся")
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

func ensureTools(ctx context.Context) (ffmpeg, ffprobe, whisper string, err error) {
	dir, err := toolDir()
	if err != nil {
		return "", "", "", err
	}
	ffmpeg, err = ensureBin(ctx, dir, "ffmpeg", true)
	if err != nil {
		return "", "", "", err
	}
	ffprobe, err = ensureBin(ctx, dir, "ffprobe", true)
	if err != nil {
		return "", "", "", err
	}
	whisper, err = ensureBin(ctx, dir, "whisper-cli", false)
	if err != nil {
		return "", "", "", err
	}
	return ffmpeg, ffprobe, whisper, nil
}

func oldModelPaths(name string) []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".local", "share", "mtslink-transcribe", "models", name))
		out = append(out, filepath.Join(home, "Library", "Caches", "mtslink-transcribe", "models", name))
	}
	if dir, err := os.UserCacheDir(); err == nil {
		out = append(out, filepath.Join(dir, "mtslink-transcribe", "models", name))
	}
	return out
}

func cacheBase() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mtslink-transcribe"), nil
}

func toolDir() (string, error) {
	base, err := cacheBase()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "bin", runtime.GOOS+"-"+runtime.GOARCH)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func ensureBin(ctx context.Context, cacheDir, name string, fetch bool) (string, error) {
	if p := findTool(name, exeDir(), cacheDir); p != "" {
		return p, nil
	}
	if fetch {
		if err := fetchFFmpeg(ctx, cacheDir, name); err != nil {
			if p, lookErr := exec.LookPath(name); lookErr == nil {
				fmt.Fprintf(os.Stderr, "%s: качалка не сработала (%v), беру из PATH\n", name, err)
				return p, nil
			}
			return "", err
		}
		if p := findTool(name, cacheDir); p != "" {
			return p, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	if name == "whisper-cli" {
		return "", fmt.Errorf("нет whisper-cli рядом с бинарём или в PATH: upstream не публикует готовые сборки")
	}
	return "", fmt.Errorf("нет %s", name)
}

func findTool(name string, dirs ...string) string {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err == nil && !st.IsDir() && st.Size() > 0 && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func fetchFFmpeg(ctx context.Context, dir, name string) error {
	pins, ok := ffmpegPins[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return fmt.Errorf("нет пиннутого ffmpeg для %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	url := pins[0]
	if name == "ffprobe" {
		url = pins[1]
	}
	fmt.Fprintf(os.Stderr, "качаю %s 9.1\n", name)
	body, err := httpGet(ctx, url)
	if err != nil {
		return err
	}
	sum, err := httpGet(ctx, url+".sha256")
	if err != nil {
		return fmt.Errorf("sha256: %w", err)
	}
	want, err := parseSHA256Line(string(sum))
	if err != nil {
		return err
	}
	got := sha256.Sum256(body)
	if hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("%s: sha256 не сошёлся", name)
	}
	bin, err := unzipNamed(body, name)
	if err != nil {
		return err
	}
	dest := filepath.Join(dir, name)
	tmp := dest + ".part"
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

func httpGet(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func parseSHA256Line(s string) (string, error) {
	f := strings.Fields(s)
	if len(f) == 0 || len(f[0]) != 64 {
		return "", fmt.Errorf("битый sha256")
	}
	return strings.ToLower(f[0]), nil
}

func unzipNamed(zipBytes []byte, name string) ([]byte, error) {
	r, err := zip.NewReader(bytesReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, err
	}
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if filepath.Base(f.Name) != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	return nil, fmt.Errorf("в архиве нет %s", name)
}

func bytesReader(b []byte) *bytesReaderAt { return &bytesReaderAt{b: b} }

type bytesReaderAt struct{ b []byte }

func (r *bytesReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(r.b)) {
		return 0, io.EOF
	}
	n := copy(p, r.b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
