package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func formatStamp(ms int) string {
	if ms < 0 {
		ms = 0
	}
	s := ms / 1000
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, (s/60)%60, s%60)
}

func renderTxt(segs []Segment) string {
	var b []byte
	for i, s := range segs {
		if i > 0 {
			b = append(b, '\n')
		}
		b = append(b, fmt.Sprintf("[%s] %s: %s\n", formatStamp(s.StartMs), s.Speaker, s.Text)...)
	}
	return string(b)
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".part-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeOutputs(txtPath string, segs []Segment, alsoJSON bool) (string, error) {
	if err := writeAtomic(txtPath, []byte(renderTxt(segs))); err != nil {
		return "", err
	}
	jsonPath := ""
	if alsoJSON {
		jsonPath = txtPath[:len(txtPath)-len(filepath.Ext(txtPath))] + ".json"
		payload, err := json.MarshalIndent(exportSegs(segs), "", "  ")
		if err != nil {
			return "", err
		}
		payload = append(payload, '\n')
		if err := writeAtomic(jsonPath, payload); err != nil {
			return "", err
		}
	}
	return jsonPath, nil
}

func exportSegs(segs []Segment) []Segment {
	out := make([]Segment, len(segs))
	for i, s := range segs {
		out[i] = Segment{StartMs: s.StartMs, EndMs: s.EndMs, Speaker: s.Speaker, Text: s.Text, TrackID: s.TrackID}
	}
	return out
}
