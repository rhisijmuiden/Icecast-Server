package icecast

import (
	"encoding/xml"
	"math"
	"strconv"
	"strings"
	"time"
)

type xmlTrack struct {
	Title   string `xml:"title"`
	Creator string `xml:"creator"`
	Started int64  `xml:"started"` // unix seconds
}

type xmlSource struct {
	Mount        string     `xml:"mount,attr"`
	Listeners    int        `xml:"listeners"`
	Peak         int        `xml:"listener_peak"`
	Name         string     `xml:"server_name"`
	Description  string     `xml:"server_description"`
	Genre        string     `xml:"genre"`
	Type         string     `xml:"server_type"`
	Subtype      string     `xml:"subtype"`
	Bitrate      string     `xml:"bitrate"`
	IceBitrate   string     `xml:"ice-bitrate"`
	AudioInfo    string     `xml:"audio_info"`
	BytesSent    int64      `xml:"total_bytes_sent"`
	BytesRead    int64      `xml:"total_bytes_read"`
	Start        string     `xml:"stream_start_iso8601"`
	DisplayTitle string     `xml:"display-title"`
	Title        string     `xml:"title"`
	Artist       string     `xml:"artist"`
	Tracks       []xmlTrack `xml:"playlist>trackList>track"`
}

// Source is one mount in the statistics.
type Source struct {
	Mount, Name, Description, Genre, Title string
	ContentType, Format                    string
	Bitrate                                int // kbps, 0 = unknown
	Listeners, Peak                        int
	BytesSent                              int64
	Since                                  int64 // unix seconds, 0 = unknown
	TitleSince                             int64 // start of the current title, 0 = unknown
	Live                                   bool  // false for an idle on-demand or failing relay
}

type Stats struct {
	ServerID    string // for example "Icecast 2.5.0"
	Instance    string // changes when the server restarts
	Host        string
	ServerStart int64
	Sources     []Source
}

func (s *Stats) Source(mount string) *Source {
	for i := range s.Sources {
		if s.Sources[i].Mount == mount {
			return &s.Sources[i]
		}
	}
	return nil
}

func ParseStats(data []byte) (*Stats, error) {
	var doc struct {
		XMLName  xml.Name    `xml:"icestats"`
		ServerID string      `xml:"server_id"`
		Instance string      `xml:"instance_uuid"`
		Host     string      `xml:"host"`
		Start    string      `xml:"server_start_iso8601"`
		Sources  []xmlSource `xml:"source"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	st := &Stats{ServerID: doc.ServerID, Instance: doc.Instance, Host: doc.Host, ServerStart: unix(doc.Start)}
	for _, x := range doc.Sources {
		st.Sources = append(st.Sources, x.source(time.Now()))
	}
	return st, nil
}

func (x xmlSource) source(now time.Time) Source {
	s := Source{
		Mount: x.Mount, Name: specified(x.Name), Description: specified(x.Description), Genre: x.Genre,
		Title: x.title(), ContentType: x.Type, Format: FormatLabel(x.Type, x.Subtype),
		Listeners: x.Listeners, Peak: x.Peak, BytesSent: x.BytesSent, Since: unix(x.Start),
	}
	if n := len(x.Tracks); n > 0 && s.Title != "" {
		s.TitleSince = x.Tracks[n-1].Started
	}
	s.Live = x.Type != "" && s.Since > 0
	s.Bitrate = x.bitrate(now.Unix() - s.Since)
	return s
}

// specified drops Icecast's placeholder texts.
func specified(s string) string {
	if strings.HasPrefix(s, "Unspecified ") {
		return ""
	}
	return s
}

func (x xmlSource) title() string {
	join := func(artist, title string) string {
		if artist != "" && title != "" {
			return artist + " - " + title
		}
		return title
	}
	// The last track is the current one. Unlike the display title it also has the
	// artist of Ogg streams and every character of MP3 titles.
	if n := len(x.Tracks); n > 0 {
		if t := join(x.Tracks[n-1].Creator, x.Tracks[n-1].Title); t != "" {
			return t
		}
	}
	if x.DisplayTitle != "" {
		return x.DisplayTitle
	}
	return join(x.Artist, x.Title)
}

// ParseBitrate reads an announced bitrate such as "128" or "128000"; 0 = unknown.
func ParseBitrate(v string) int {
	v, _, _ = strings.Cut(v, ",") // shoutcast sometimes repeats the value
	n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || !(n > 0 && n < 1e8) {
		return 0
	}
	if n >= 5000 { // some encoders send bit/s
		n /= 1000
	}
	return int(math.Round(n))
}

func (x xmlSource) bitrate(age int64) int {
	for _, v := range []string{x.Bitrate, x.IceBitrate} {
		if n := ParseBitrate(v); n > 0 {
			return n
		}
	}
	for _, part := range strings.Split(x.AudioInfo, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		if n := ParseBitrate(v); n > 0 && strings.HasSuffix(k, "bitrate") {
			return n
		}
	}
	// Not announced: estimate from the received bytes.
	if age < 60 || x.BytesRead == 0 {
		return 0
	}
	kbps := float64(x.BytesRead) * 8 / 1000 / float64(age)
	for _, std := range []float64{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320} {
		if math.Abs(kbps-std)/std < 0.05 {
			return int(std)
		}
	}
	return int(math.Round(kbps))
}

// FormatLabel makes a short name for a stream format.
func FormatLabel(contentType, subtype string) string {
	ct, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	ct = strings.TrimSpace(ct)
	switch ct {
	case "":
		return ""
	case "audio/mpeg", "audio/mp3":
		return "MP3"
	case "audio/aac", "audio/aacp", "audio/x-aac", "audio/mp4":
		return "AAC"
	case "audio/flac":
		return "FLAC"
	case "application/ogg", "audio/ogg", "video/ogg":
		if subtype != "" {
			return strings.ReplaceAll(subtype, "/", "+")
		}
		return "Ogg"
	case "audio/webm", "video/webm":
		return "WebM"
	case "video/x-matroska", "audio/x-matroska":
		return "Matroska"
	}
	_, name, _ := strings.Cut(ct, "/")
	return strings.ToUpper(strings.TrimPrefix(name, "x-"))
}

func unix(iso string) int64 {
	for _, layout := range []string{"2006-01-02T15:04:05-0700", time.RFC3339} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t.Unix()
		}
	}
	return 0
}
