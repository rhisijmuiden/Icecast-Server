<img src="branding/logo/favicon.svg" width="64" alt="">

# Icecast Server

Icecast 2.5 met een modern beheerpaneel, statistieken die bewaard blijven, een nieuwe pagina voor je luisteraars en één Debian-pakket dat alles installeert.

[English](README.md)

![Overzicht van het beheerpaneel](docs/screenshots/overview-nl.png)

## Installeren

Op Debian 12, Debian 13 of Ubuntu 24.04 (Intel/AMD en ARM):

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/Icecast-Server/master/packaging/install.sh | sudo sh
```

Of download de `.deb` voor jouw systeem bij [Releases](https://github.com/rhisijmuiden/Icecast-Server/releases) en voer `sudo apt install ./icecast-server_*.deb` uit.

Aan het einde zie je het adres van het paneel en je wachtwoord:

| Wat | Adres |
| --- | --- |
| Beheerpaneel | `https://jouw-server:8008` |
| Pagina voor luisteraars | `http://jouw-server:8000` |

Het paneel maakt zelf een certificaat, dus je browser waarschuwt één keer. Had je `icecast2` van Debian? Dan worden de instellingen en wachtwoorden overgenomen en verdwijnt het oude pakket.

## Wat je krijgt

- **Statistieken** per mount over een dag, week, maand of jaar. Ook zie je welke titels luisteraars trokken. Alleen totalen, nooit IP-adressen van luisteraars.
- **Wachtwoorden** wijzigen voor beheerder, bron en relay. Icecast gebruikt het nieuwe meteen en niemand valt weg.
- **Relays** toevoegen, via http of https, en eerst testen.
- **Mounts**, **mailmeldingen** via je eigen SMTP-server, **back-ups** van elke wijziging, **logboeken** en **updates** met keuze tussen productie en test.
- **Een luisterpagina** met speler, live titels en de laatst gedraaide titels.
- **Een speler voor je eigen website**: kies vorm en kleuren in het paneel, kopieer de code en plak die op je site. Een https-website speelt alleen streams die zelf ook een https-adres hebben.

Wachtwoord vergeten? `sudo icecast-panel reset-password`

Meer uitleg staat in de [Engelse readme](README.md).

Icecast is gemaakt door het [Icecast-team van Xiph.Org](https://icecast.org) en valt onder de GNU GPL versie 2. Dit is een zelfstandige fork, geen officiële Icecast-uitgave. Powered by [RHIS](https://rhis.nl).
