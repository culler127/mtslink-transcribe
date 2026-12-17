package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestParseURL(t *testing.T) {
	e, r, err := parseRecordURL("https://my.mts-link.ru/112133083/30097579952/record-new/29796905139/record-file/2233300623")
	if err != nil || e != "29796905139" || r != "2233300623" {
		t.Fatalf("%s %s %v", e, r, err)
	}
	e, r, err = parseRecordURL("https://my.mts-link.ru/1/2/record-new/9")
	if err != nil || e != "9" || r != "" {
		t.Fatalf("short %s %s %v", e, r, err)
	}
	if _, _, err := parseRecordURL("https://example.com/nope"); err == nil {
		t.Fatal("want error")
	}
}

func TestSpeakersDeleteOnlyAndUpdate(t *testing.T) {
	raw := []byte(`{"eventLogs":[
		{"module":"conference.add","data":{"id":1,"user":{"name":"Иван","secondName":"Старый"}}},
		{"module":"conference.update","data":{"id":1,"user":{"name":"Иван","secondName":"Новый"}}},
		{"module":"conference.delete","data":{"id":2,"user":{"nickname":"Только Ник"}}}
	]}`)
	var doc flowDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	names := speakerNames(doc.EventLogs)
	if names[1] != "Иван Новый" || names[2] != "Только Ник" {
		t.Fatalf("%v", names)
	}
}

func TestCanonicalStripsQuery(t *testing.T) {
	a, err := canonicalMedia("https://cdn.example/a.mp4?expires=1&sig=abc")
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalMedia("https://cdn.example/a.mp4?expires=9&sig=zzz")
	if err != nil {
		t.Fatal(err)
	}
	if a != b || a != "https://cdn.example/a.mp4" {
		t.Fatalf("%s %s", a, b)
	}
	raw := []byte(`{"eventLogs":[
		{"id":10,"module":"mediasession.add","relativeTime":1,"data":{"url":"https://cdn.example/a.mp4?sig=1","stream":{"conference":{"id":1}}}},
		{"id":11,"module":"mediasession.add","relativeTime":2,"data":{"url":"https://cdn.example/a.mp4?sig=2","stream":{"conference":{"id":1}}}}
	]}`)
	var doc flowDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	tracks, err := mediaTracks(doc.EventLogs, map[int64]string{1: "А"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 2 || tracks[0].Canonical != tracks[1].Canonical {
		t.Fatalf("%+v", tracks)
	}
}

func TestTooShortBoundary(t *testing.T) {
	if !tooShort(29.999) || tooShort(30) || tooShort(30.1) {
		t.Fatal("boundary")
	}
}

func TestAssembleSort(t *testing.T) {
	tracks := []track{
		{RelativeTime: 10, Speaker: "Б", Canonical: "b", TrackID: "2"},
		{RelativeTime: 1.5, Speaker: "А", Canonical: "a", TrackID: "1"},
	}
	by := map[string][]asrSeg{
		"a": {{FromMs: 500, ToMs: 1500, Text: " раз"}},
		"b": {{FromMs: 0, ToMs: 100, Text: "два"}},
	}
	segs := assemble(tracks, by)
	if len(segs) != 2 {
		t.Fatal(len(segs))
	}
	if segs[0].StartMs != 2000 || segs[0].Speaker != "А" || segs[0].Text != "раз" {
		t.Fatalf("first %+v", segs[0])
	}
	if segs[1].StartMs != 10000 || segs[1].Speaker != "Б" {
		t.Fatalf("second %+v", segs[1])
	}
	if formatStamp(segs[0].StartMs) != "00:00:02" || formatStamp(3661000) != "01:01:01" {
		t.Fatal(formatStamp(segs[0].StartMs), formatStamp(3661000))
	}
}

func TestASRKeyChanges(t *testing.T) {
	a := sha256String("wav\nwhisper\nmodel-a\nru\noj-v1")
	b := sha256String("wav\nwhisper\nmodel-b\nru\noj-v1")
	c := sha256String("wav\nwhisper\nmodel-a\nen\noj-v1")
	if a == b || a == c {
		t.Fatal("key must change")
	}
}

func TestPartialNotReady(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, ".part-abc")
	if err := os.WriteFile(part, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.mp4")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if fileNonEmpty(part) || fileNonEmpty(empty) || fileNonEmpty(filepath.Join(dir, "nope")) {
		t.Fatal("partial or empty counted as ready")
	}
}
