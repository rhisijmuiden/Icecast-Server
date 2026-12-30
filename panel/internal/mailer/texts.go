package mailer

import (
	"fmt"
	"strings"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
)

// Kind of alert.
type Kind string

const (
	SourceDown      Kind = "sourceDown"
	SourceUp        Kind = "sourceUp"
	ServerDown      Kind = "serverDown"
	ServerUp        Kind = "serverUp"
	PasswordChanged Kind = "passwordChanged"
	UpdateAvailable Kind = "updateAvailable"
	Test            Kind = "test"
)

type Event struct {
	Kind   Kind
	Detail string // mount, password kind or version; replaces %s
	At     time.Time
}

func (e Event) enabled(ev state.Events) bool {
	switch e.Kind {
	case SourceDown:
		return ev.SourceDown
	case SourceUp:
		return ev.SourceUp
	case ServerDown, ServerUp:
		return ev.ServerDown
	case PasswordChanged:
		return ev.PasswordChanged
	case UpdateAvailable:
		return ev.UpdateAvailable
	}
	return false
}

// subject, body
var texts = map[string]map[Kind][2]string{
	"en": {
		SourceDown:      {"%s is off air", "The source of %s has disconnected. Listeners no longer hear this stream."},
		SourceUp:        {"%s is back on air", "The source of %s is connected again."},
		ServerDown:      {"Icecast is not responding", "The panel can no longer reach the Icecast server."},
		ServerUp:        {"Icecast is responding again", "The panel can reach the Icecast server again."},
		PasswordChanged: {"Password changed", "The %s password of this server was changed. If this was not you, log in and set new passwords."},
		UpdateAvailable: {"Version %s is available", "Version %s can be installed from the panel."},
		Test:            {"Test message", "The mail settings of the panel work."},
	},
	"nl": {
		SourceDown:      {"%s is uit de lucht", "De bron van %s heeft de verbinding verbroken. Luisteraars horen deze stream niet meer."},
		SourceUp:        {"%s is weer in de lucht", "De bron van %s is weer verbonden."},
		ServerDown:      {"Icecast reageert niet", "Het paneel kan de Icecast-server niet meer bereiken."},
		ServerUp:        {"Icecast reageert weer", "Het paneel kan de Icecast-server weer bereiken."},
		PasswordChanged: {"Wachtwoord gewijzigd", "Het %s-wachtwoord van deze server is gewijzigd. Was jij dit niet, log dan in en stel nieuwe wachtwoorden in."},
		UpdateAvailable: {"Versie %s is beschikbaar", "Versie %s kan vanuit het paneel worden geïnstalleerd."},
		Test:            {"Testbericht", "De mailinstellingen van het paneel werken."},
	},
}

func (e Event) text(lang, host string) (subject, body string) {
	when := "Time"
	if lang == "nl" {
		when = "Tijd"
	} else {
		lang = "en"
	}
	t := texts[lang][e.Kind]
	fill := func(s string) string { return strings.ReplaceAll(s, "%s", e.Detail) }
	subject = fmt.Sprintf("[%s] %s", host, fill(t[0]))
	body = fmt.Sprintf("%s\n\nServer: %s\n%s: %s", fill(t[1]), host, when, e.At.Format("2006-01-02 15:04 MST"))
	return subject, body
}
