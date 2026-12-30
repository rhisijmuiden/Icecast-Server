package icecast

import (
	"testing"
	"time"
)

// Shortened from a real Icecast 2.5.0 answer.
const statsXML = `<?xml version="1.0"?>
<icestats><modules/><instance_uuid>u1</instance_uuid><server_id>Icecast 2.5.0</server_id>
<server_start_iso8601>2026-12-30T00:40:32+0000</server_start_iso8601>
<source mount="/demo.mp3"><display-title>Art - Tw&amp;#322;o</display-title><listener_peak>3</listener_peak><listeners>1</listeners>
<server_description>Unspecified description</server_description><server_name>Demo</server_name><server_type>audio/mpeg</server_type>
<stream_start_iso8601>2026-12-30T00:40:33+0000</stream_start_iso8601><total_bytes_sent>77315</total_bytes_sent><audio_info>ice-bitrate=128</audio_info>
<playlist version="1" xmlns="http://xspf.org/ns/0/"><trackList><track><title>Art - One</title><started>1798591300</started></track><track><title>Art - Twło</title><started>1798591500</started></track></trackList></playlist></source>
<source mount="/r.opus"><server_type>audio/ogg</server_type><subtype>Opus</subtype><stream_start_iso8601>2026-12-30T00:40:33+0000</stream_start_iso8601>
<playlist xmlns="http://xspf.org/ns/0/"><trackList><track/><track><creator>A</creator><title>B</title></track></trackList></playlist></source>
<source mount="/idle"><listeners>0</listeners><metadata/></source></icestats>`

func TestParseStats(t *testing.T) {
	st, err := ParseStats([]byte(statsXML))
	if err != nil || len(st.Sources) != 3 || st.Instance != "u1" || st.ServerStart != 1798591232 {
		t.Fatalf("%+v %v", st, err)
	}
	a, b := st.Source("/demo.mp3"), st.Source("/r.opus")
	if a.Title != "Art - Twło" || a.TitleSince != 1798591500 || a.Format != "MP3" || a.Bitrate != 128 || a.Description != "" || !a.Live || a.Peak != 3 {
		t.Errorf("%+v", a)
	}
	if b.Title != "A - B" || b.Format != "Opus" {
		t.Errorf("%+v", b)
	}
	if st.Source("/idle").Live {
		t.Error("an idle relay is not live")
	}
}

func TestBitrateEstimate(t *testing.T) {
	x := xmlSource{Type: "audio/mpeg", Start: "2026-12-30T00:00:00+0000", BytesRead: 16000 * 100}
	if s := x.source(time.Unix(unix(x.Start)+100, 0)); s.Bitrate != 128 {
		t.Error(s.Bitrate)
	}
}

func TestAgentGroup(t *testing.T) {
	for ua, want := range map[string]string{
		"VLC/3.0.20 LibVLC/3.0.20": "VLC", "Mozilla/5.0 (X11) Firefox/140": "Browser", "Linux UPnP/1.0 Sonos/80.1": "Sonos", "": "Other",
		"icecast-panel": "Panel", "Icecast 2.5.0": "Relay",
	} {
		if got := AgentGroup(ua); got != want {
			t.Errorf("%q: %s", ua, got)
		}
	}
}
