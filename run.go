package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const convTag = "a0-mono-16000-s16le"

func cacheRoot(eventID, recordID string) (string, error) {
	base, err := cacheBase()
	if err != nil {
		return "", err
	}
	id := eventID
	if recordID != "" {
		id += "-" + recordID
	}
	return filepath.Join(base, id), nil
}

func defaultModel() (string, error) {
	base, err := cacheBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "models", "ggml-breeze-asr-25-q5_k.bin"), nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fileNonEmpty(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Size() > 0 && !strings.HasPrefix(filepath.Base(path), ".")
}

type probeInfo struct {
	hasAudio bool
	seconds  float64
	known    bool
}

func probe(ffprobe, path string) (probeInfo, error) {
	cmd := exec.Command(ffprobe, "-v", "error", "-show_entries", "format=duration:stream=codec_type", "-of", "json", path)
	out, err := cmd.Output()
	if err != nil {
		return probeInfo{}, fmt.Errorf("ffprobe: %w", err)
	}
	var doc struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
		} `json:"streams"`
	}
	if json.Unmarshal(out, &doc) != nil {
		return probeInfo{}, fmt.Errorf("ffprobe: не json")
	}
	info := probeInfo{}
	for _, s := range doc.Streams {
		if s.CodecType == "audio" {
			info.hasAudio = true
		}
	}
	if doc.Format.Duration != "" && doc.Format.Duration != "N/A" {
		if n, err := strconv.ParseFloat(doc.Format.Duration, 64); err == nil {
			info.seconds = n
			info.known = true
		}
	}
	return info, nil
}

func fetchFlow(ctx context.Context, eventID, recordID, sessionID string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, flowURL(eventID, recordID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mtslink-transcribe")
	if sessionID != "" {
		req.AddCookie(&http.Cookie{Name: "sessionId", Value: sessionID})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("flow %d: нужен --session-id", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("flow %d", resp.StatusCode)
	}
	return body, nil
}

func download(ctx context.Context, rawURL, dest, sessionID string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".part-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mtslink-transcribe")
	if sessionID != "" {
		req.AddCookie(&http.Cookie{Name: "sessionId", Value: sessionID})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("скачивание %d: нужен --session-id", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("скачивание %d", resp.StatusCode)
	}
	n, err := io.Copy(tmp, resp.Body)
	if err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if resp.ContentLength > 0 && n != resp.ContentLength {
		return fmt.Errorf("обрыв: %d из %d", n, resp.ContentLength)
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return err
	}
	ok = true
	return nil
}

func runCmd(bin string, args ...string) error {
	cmd := exec.Command(bin, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(buf.String())
		if len(msg) > 2000 {
			msg = msg[len(msg)-2000:]
		}
		if msg == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

func toWAV(ffmpeg, src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".part-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	tmp.Close()
	os.Remove(tmpName)
	err = runCmd(ffmpeg, "-hide_banner", "-loglevel", "error", "-i", src, "-map", "0:a:0", "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", "-y", tmpName)
	if err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, dest)
}

type whisperJSON struct {
	Transcription []struct {
		Offsets struct {
			From int `json:"from"`
			To   int `json:"to"`
		} `json:"offsets"`
		Text string `json:"text"`
	} `json:"transcription"`
}

func transcribe(whisper, model, lang, wav, dest string) error {
	dir, err := os.MkdirTemp(filepath.Dir(dest), ".asr-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	base := filepath.Join(dir, "out")
	if err := runCmd(whisper, "-m", model, "-l", lang, "-f", wav, "-oj", "-np", "-of", base); err != nil {
		return err
	}
	raw, err := os.ReadFile(base + ".json")
	if err != nil {
		return fmt.Errorf("whisper не записал json: %w", err)
	}
	var doc whisperJSON
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("whisper json: %w", err)
	}
	norm := struct {
		Segments []asrSeg `json:"segments"`
	}{}
	for _, t := range doc.Transcription {
		if t.Offsets.From < 0 || t.Offsets.To < t.Offsets.From {
			return fmt.Errorf("whisper: битые offsets %d..%d", t.Offsets.From, t.Offsets.To)
		}
		norm.Segments = append(norm.Segments, asrSeg{FromMs: t.Offsets.From, ToMs: t.Offsets.To, Text: strings.TrimSpace(t.Text)})
	}
	payload, err := json.Marshal(norm)
	if err != nil {
		return err
	}
	return writeAtomic(dest, payload)
}

func loadASR(path string) ([]asrSeg, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Segments []asrSeg `json:"segments"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	for _, s := range doc.Segments {
		if s.FromMs < 0 || s.ToMs < s.FromMs {
			return nil, fmt.Errorf("битый asr")
		}
	}
	return doc.Segments, nil
}

type counters struct {
	add, unique, downloaded, short, noAudio, recognized int
}

func process(ctx context.Context, eventID, recordID, sessionID, model, lang string) ([]Segment, counters, error) {
	var c counters
	ffmpeg, ffprobe, whisper, err := ensureTools(ctx)
	if err != nil {
		return nil, c, err
	}
	def, err := defaultModel()
	if err != nil {
		return nil, c, err
	}
	if st, statErr := os.Stat(model); statErr != nil || st.Size() != breezeSize {
		if model != def {
			return nil, c, fmt.Errorf("нет модели: %s", model)
		}
		if err := ensureModel(ctx, model); err != nil {
			return nil, c, err
		}
	}
	root, err := cacheRoot(eventID, recordID)
	if err != nil {
		return nil, c, err
	}
	fmt.Fprintf(os.Stderr, "flow %s\n", eventID)
	body, err := fetchFlow(ctx, eventID, recordID, sessionID)
	if err != nil {
		return nil, c, err
	}
	if err := writeAtomic(filepath.Join(root, "flow.json"), body); err != nil {
		return nil, c, err
	}
	var doc flowDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, c, fmt.Errorf("flow json: %w", err)
	}
	names := speakerNames(doc.EventLogs)
	tracks, err := mediaTracks(doc.EventLogs, names)
	if err != nil {
		return nil, c, err
	}
	c.add = len(tracks)
	fmt.Fprintf(os.Stderr, "дорожек mediasession.add: %d\n", c.add)

	ffmpegHash, err := hashFile(ffmpeg)
	if err != nil {
		return nil, c, err
	}
	whisperHash, err := hashFile(whisper)
	if err != nil {
		return nil, c, err
	}
	fmt.Fprintf(os.Stderr, "хеш модели...\n")
	modelHash, err := hashFile(model)
	if err != nil {
		return nil, c, err
	}

	asrCache := map[string][]asrSeg{}
	seenCanon := map[string]bool{}

	for _, t := range tracks {
		if seenCanon[t.Canonical] {
			continue
		}
		seenCanon[t.Canonical] = true
		c.unique++
		rawPath := filepath.Join(root, "raw", sha256String(t.Canonical)+".mp4")
		if !fileNonEmpty(rawPath) {
			fmt.Fprintf(os.Stderr, "качаю %s\n", t.Speaker)
			if err := download(ctx, t.URL, rawPath, sessionID); err != nil {
				return nil, c, fmt.Errorf("%s: %w", t.Speaker, err)
			}
			c.downloaded++
		}
		info, err := probe(ffprobe, rawPath)
		if err != nil {
			os.Remove(rawPath)
			return nil, c, fmt.Errorf("%s: %w", t.Speaker, err)
		}
		wavPath := filepath.Join(root, "wav", sha256String(t.Canonical+"\n"+ffmpegHash+"\n"+convTag)+".wav")
		if !info.known || !info.hasAudio {
			if !fileNonEmpty(wavPath) || !wavOK(ffprobe, wavPath) {
				if err := toWAV(ffmpeg, rawPath, wavPath); err != nil {
					if !info.hasAudio {
						fmt.Fprintf(os.Stderr, "нет аудио: %s\n", t.Speaker)
						c.noAudio++
						seenCanon[t.Canonical] = false
						continue
					}
					return nil, c, fmt.Errorf("%s: %w", t.Speaker, err)
				}
			}
			winfo, err := probe(ffprobe, wavPath)
			if err != nil || !winfo.hasAudio {
				fmt.Fprintf(os.Stderr, "нет аудио: %s\n", t.Speaker)
				c.noAudio++
				seenCanon[t.Canonical] = false
				continue
			}
			info = winfo
		}
		if !info.hasAudio {
			fmt.Fprintf(os.Stderr, "нет аудио: %s\n", t.Speaker)
			c.noAudio++
			seenCanon[t.Canonical] = false
			continue
		}
		if tooShort(info.seconds) {
			fmt.Fprintf(os.Stderr, "короткая %.0fс: %s\n", info.seconds, t.Speaker)
			c.short++
			seenCanon[t.Canonical] = false
			continue
		}
		if !fileNonEmpty(wavPath) || !wavOK(ffprobe, wavPath) {
			fmt.Fprintf(os.Stderr, "wav %s\n", t.Speaker)
			if err := toWAV(ffmpeg, rawPath, wavPath); err != nil {
				return nil, c, fmt.Errorf("%s: %w", t.Speaker, err)
			}
			if !wavOK(ffprobe, wavPath) {
				return nil, c, fmt.Errorf("%s: wav битый", t.Speaker)
			}
		}
		wavHash, err := hashFile(wavPath)
		if err != nil {
			return nil, c, err
		}
		asrPath := filepath.Join(root, "asr", sha256String(wavHash+"\n"+whisperHash+"\n"+modelHash+"\n"+lang+"\n"+"oj-v1")+".json")
		segs, err := loadASR(asrPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "whisper %s\n", t.Speaker)
			if err := transcribe(whisper, model, lang, wavPath, asrPath); err != nil {
				return nil, c, fmt.Errorf("%s: %w", t.Speaker, err)
			}
			segs, err = loadASR(asrPath)
			if err != nil {
				return nil, c, err
			}
		}
		asrCache[t.Canonical] = segs
		c.recognized++
	}

	var keep []track
	for _, t := range tracks {
		if _, ok := asrCache[t.Canonical]; ok {
			keep = append(keep, t)
		}
	}
	fmt.Fprintf(os.Stderr, "add=%d unique=%d downloaded=%d short=%d noaudio=%d recognized=%d\n",
		c.add, c.unique, c.downloaded, c.short, c.noAudio, c.recognized)
	return assemble(keep, asrCache), c, nil
}

func wavOK(ffprobe, path string) bool {
	info, err := probe(ffprobe, path)
	return err == nil && info.hasAudio && info.known && info.seconds > 0
}
