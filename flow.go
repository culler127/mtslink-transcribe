package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var recordURL = regexp.MustCompile(`^https://my\.mts-link\.ru/(?:[^/]+/)?\d+/\d+/record-new/(\d+)(?:/record-file/(\d+))?$`)

func parseRecordURL(raw string) (eventID, recordID string, err error) {
	m := recordURL.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return "", "", fmt.Errorf("не та ссылка: нужен .../record-new/<id> или .../record-file/<id>")
	}
	return m[1], m[2], nil
}

func flowURL(eventID, recordID string) string {
	if recordID == "" {
		return "https://my.mts-link.ru/api/eventsessions/" + eventID + "/record?withoutCuts=false"
	}
	return "https://my.mts-link.ru/api/event-sessions/" + eventID + "/record-files/" + recordID + "/flow?withoutCuts=false"
}

// canonicalMedia — ключ кэша. Подпись и expires в query не входят.
func canonicalMedia(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Path == "" {
		return "", fmt.Errorf("битый media url")
	}
	return u.Scheme + "://" + u.Host + u.Path, nil
}

func sha256Bytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sha256String(s string) string { return sha256Bytes([]byte(s)) }

type flexID int64

func (f *flexID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			return nil
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*f = flexID(n)
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexID(n)
	return nil
}

type flowEvent struct {
	ID           flexID          `json:"id"`
	Module       string          `json:"module"`
	RelativeTime float64         `json:"relativeTime"`
	Data         json.RawMessage `json:"data"`
}

type flowDoc struct {
	EventLogs []flowEvent `json:"eventLogs"`
}

type userName struct {
	Name       string `json:"name"`
	SecondName string `json:"secondName"`
	Nickname   string `json:"nickname"`
}

func (u userName) display() string {
	n := strings.TrimSpace(strings.TrimSpace(u.Name) + " " + strings.TrimSpace(u.SecondName))
	if n != "" {
		return n
	}
	return strings.TrimSpace(u.Nickname)
}

type confData struct {
	ID   flexID   `json:"id"`
	User userName `json:"user"`
}

type mediaData struct {
	URL    string `json:"url"`
	Stream struct {
		Conference struct {
			ID flexID `json:"id"`
		} `json:"conference"`
	} `json:"stream"`
}

// speakerNames — последнее непустое имя в исходном порядке add/update/delete.
func speakerNames(events []flowEvent) map[int64]string {
	names := map[int64]string{}
	for _, e := range events {
		switch e.Module {
		case "conference.add", "conference.update", "conference.delete":
		default:
			continue
		}
		var d confData
		if json.Unmarshal(e.Data, &d) != nil || d.ID == 0 {
			continue
		}
		if n := d.User.display(); n != "" {
			names[int64(d.ID)] = n
		}
	}
	return names
}

type track struct {
	EventID      int64
	RelativeTime float64
	Speaker      string
	URL          string
	Canonical    string
	TrackID      string
}

func mediaTracks(events []flowEvent, names map[int64]string) ([]track, error) {
	var out []track
	seenPath := map[string]string{}
	for _, e := range events {
		if e.Module != "mediasession.add" {
			continue
		}
		var d mediaData
		if json.Unmarshal(e.Data, &d) != nil || d.URL == "" {
			continue
		}
		can, err := canonicalMedia(d.URL)
		if err != nil {
			return nil, err
		}
		if prev, ok := seenPath[can]; ok && prev != d.URL && canonicalPath(prev) != canonicalPath(d.URL) {
			return nil, fmt.Errorf("коллизия ключа кэша у разных файлов")
		}
		seenPath[can] = d.URL
		cid := int64(d.Stream.Conference.ID)
		who := names[cid]
		if who == "" {
			if cid != 0 {
				who = fmt.Sprintf("conference-%d", cid)
			} else {
				who = "unknown"
			}
		}
		id := int64(e.ID)
		tid := strconv.FormatInt(id, 10)
		if id == 0 {
			tid = sha256String(can + fmt.Sprintf("|%.3f", e.RelativeTime))[:12]
		}
		out = append(out, track{
			EventID:      id,
			RelativeTime: e.RelativeTime,
			Speaker:      who,
			URL:          d.URL,
			Canonical:    can,
			TrackID:      tid,
		})
	}
	return out, nil
}

func canonicalPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Path
}

func tooShort(seconds float64) bool { return seconds < 30 }

type asrSeg struct {
	FromMs int    `json:"from_ms"`
	ToMs   int    `json:"to_ms"`
	Text   string `json:"text"`
}

type Segment struct {
	StartMs int    `json:"start_ms"`
	EndMs   int    `json:"end_ms"`
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
	TrackID string `json:"track_id"`
	local   int
}

func assemble(tracks []track, byCanon map[string][]asrSeg) []Segment {
	var segs []Segment
	for _, t := range tracks {
		base := int(t.RelativeTime*1000 + 0.5)
		for _, a := range byCanon[t.Canonical] {
			text := strings.TrimSpace(a.Text)
			if text == "" {
				continue
			}
			segs = append(segs, Segment{
				StartMs: base + a.FromMs,
				EndMs:   base + a.ToMs,
				Speaker: t.Speaker,
				Text:    text,
				TrackID: t.TrackID,
				local:   a.FromMs,
			})
		}
	}
	sortSegments(segs)
	return segs
}

func sortSegments(segs []Segment) {
	// (start, end, track, speaker, local, text)
	for i := 1; i < len(segs); i++ {
		j := i
		for j > 0 && segLess(segs[j], segs[j-1]) {
			segs[j], segs[j-1] = segs[j-1], segs[j]
			j--
		}
	}
}

func segLess(a, b Segment) bool {
	if a.StartMs != b.StartMs {
		return a.StartMs < b.StartMs
	}
	if a.EndMs != b.EndMs {
		return a.EndMs < b.EndMs
	}
	if a.TrackID != b.TrackID {
		return a.TrackID < b.TrackID
	}
	if a.Speaker != b.Speaker {
		return a.Speaker < b.Speaker
	}
	if a.local != b.local {
		return a.local < b.local
	}
	return a.Text < b.Text
}
