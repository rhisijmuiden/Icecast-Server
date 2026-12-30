package icecast

import "strings"

// AgentGroup turns a user agent into a player name. Order matters: browsers
// also mention other products.
func AgentGroup(ua string) string {
	l := strings.ToLower(ua)
	for _, g := range agentGroups {
		if strings.Contains(l, g.match) {
			return g.name
		}
	}
	return "Other"
}

var agentGroups = []struct{ match, name string }{
	{"icecast-panel", "Panel"},
	{"icecast", "Relay"},
	{"sonos", "Sonos"},
	{"vlc", "VLC"},
	{"foobar2000", "foobar2000"},
	{"winamp", "Winamp"},
	{"nullsoft", "Winamp"},
	{"itunes", "Apple Music"},
	{"applecoremedia", "Apple"},
	{"tunein", "TuneIn"},
	{"alexa", "Alexa"},
	{"echo/", "Alexa"},
	{"googlecast", "Chromecast"},
	{"crkey", "Chromecast"},
	{"mpv", "mpv"},
	{"mplayer", "MPlayer"},
	{"kodi", "Kodi"},
	{"squeeze", "Squeezebox"},
	{"lyrion", "Squeezebox"},
	{"bass/", "BASS"},
	{"exoplayer", "Android app"},
	{"stagefright", "Android app"},
	{"lavf", "FFmpeg"},
	{"ffmpeg", "FFmpeg"},
	{"gstreamer", "GStreamer"},
	{"music player daemon", "MPD"},
	{"wmplayer", "Windows Media Player"},
	{"nsplayer", "Windows Media Player"},
	{"windows-media-player", "Windows Media Player"},
	{"mozilla", "Browser"},
	{"curl", "curl"},
	{"wget", "Wget"},
}
