/* Player for other websites. The same file runs in player.html and in the preview of the panel
   (panel/web/js/website-player.js), a test keeps both copies equal. Text from streams only goes in as text. */
import { playLive } from './live-audio.js';

const TEXT = {
  en: { play: 'Play {name}', stop: 'Stop {name}', idle: 'Press play to listen', loading: 'Connecting', playing: 'Live', retry: 'Connection lost, trying again', off: 'Not on air right now', error: 'Playing does not work right now, try again later', volume: 'Volume' },
  nl: { play: '{name} afspelen', stop: '{name} stoppen', idle: 'Druk op afspelen om te luisteren', loading: 'Verbinden', playing: 'Live', retry: 'Verbinding weg, we proberen het opnieuw', off: 'Nu niet in de lucht', error: 'Afspelen lukt nu niet, probeer het later opnieuw', volume: 'Volume' },
};
const SVG = 'http://www.w3.org/2000/svg', PLAY = 'M5 3l13 7-13 7z', STOP = 'M4 4h12v12H4z';
const LAYERS = ['M-10 26C90 4 170 44 290 30S470-2 600 18 780 40 900 22 1090 2 1210 22V160H-10Z', 'M-10 70C110 54 190 92 320 78S520 46 650 66 850 96 960 74 1120 52 1210 68V160H-10Z', 'M-10 112C120 124 210 86 350 100S580 134 700 114 900 90 1000 108 1130 126 1210 106V160H-10Z'];
const RETRY_MS = 5000,   // spread a little, so not every listener comes back in the same second
  RETRIES = 24;

const make = (tag, cls, props) => Object.assign(document.createElement(tag), { className: cls }, props);
function svg(box, paths, cls) {
  const el = document.createElementNS(SVG, 'svg');
  el.setAttribute('viewBox', box); el.setAttribute('class', cls); el.setAttribute('aria-hidden', 'true');
  for (const d of paths) { const p = document.createElementNS(SVG, 'path'); p.setAttribute('d', d); el.append(p); }
  return el;
}
/** Dark or white sign on the button, whichever reads best on this colour. */
function signOn(hex) {
  const [r, g, b] = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255).map(v => v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
  const light = 0.2126 * r + 0.7152 * g + 0.0722 * b;
  return 1.05 / (light + 0.05) >= (light + 0.05) / 0.0643 ? '#FFFFFF' : '#06232B';   // 0.0643: the ink colour plus 0.05
}

/**
 * src() gives the address of the stream. onAir() tells if it is on air (null = unknown), to explain a failure.
 * onState(state) hears idle, loading, playing, retry, off or error.
 */
export function createPlayer(el, { name, src, onAir = async () => null, onState = () => {}, lang = 'en', theme = 'light', layout = 'bar', color = '', logos = '' }) {
  const words = TEXT[lang] || TEXT.en, audio = new Audio();
  let state = 'idle', title = '', heard = false, tries = 0, timer = 0, turn = 0, line = new AbortController();

  const button = make('button', 'ep-play', { type: 'button' });
  const heading = make('b', 'ep-name'), status = make('span', 'ep-line'), what = make('div', 'ep-what');
  const volume = make('input', 'ep-vol', { type: 'range', min: 0, max: 1, step: 0.05, value: 0.8 });
  audio.preload = 'none';
  audio.volume = 0.8;
  volume.setAttribute('aria-label', words.volume);
  status.setAttribute('role', 'status');
  what.append(heading, status);
  el.classList.add('ep', layout === 'card' ? 'ep-card' : 'ep-bar');
  el.dataset.theme = theme === 'dark' ? 'dark' : 'light';
  el.lang = TEXT[lang] ? lang : 'en';
  if (/^#[0-9a-f]{6}$/i.test(color)) { el.style.setProperty('--ep-color', color); el.style.setProperty('--ep-sign', signOn(color)); }
  el.replaceChildren(button, what, volume);
  if (layout === 'card') {
    const by = make('span', 'ep-by', { textContent: 'Powered by' });
    by.append(make('img', '', { src: `${logos}rhis-logo${theme === 'dark' ? '-wit' : ''}.svg`, alt: 'RHIS' }));
    const ice = svg('0 0 1200 150', LAYERS, 'ep-ice');
    ice.setAttribute('preserveAspectRatio', 'none');
    el.append(ice, by);
  }

  const busy = () => ['loading', 'playing', 'retry'].includes(state);
  function draw() {
    const on = busy();
    button.replaceChildren(svg('0 0 20 20', [on ? STOP : PLAY], 'ep-sign'));
    button.setAttribute('aria-label', words[on ? 'stop' : 'play'].replace('{name}', () => name));
    heading.textContent = heading.title = name;
    status.textContent = status.title = (['idle', 'playing'].includes(state) && title) || words[state];
    el.classList.toggle('ep-on', state === 'playing');
  }
  function set(next) { if (state !== next) { state = next; draw(); onState(state); } }
  function close() {                        // without an address the connection closes, so nobody counts after stopping
    clearTimeout(timer);
    line.abort();
    audio.pause(); audio.removeAttribute('src'); audio.load();
  }
  function stop(next = 'idle') { heard = false; tries = 0; close(); set(next); }
  function open() {
    line = new AbortController();
    playLive(audio, src(), line.signal).catch(e => { if (e.name === 'NotAllowedError' && busy()) stop(); });
  }
  async function lost() {
    if (!busy() || !audio.hasAttribute('src')) return;
    close();
    if (heard && tries < RETRIES) { tries++; set('retry'); timer = setTimeout(open, RETRY_MS * (0.6 + Math.random())); return; }
    const mine = turn, refused = !heard;
    const live = await onAir().catch(() => null);
    if (mine === turn) stop(live === true && refused ? 'error' : 'off');
  }
  audio.addEventListener('playing', () => { if (busy()) { heard = true; tries = 0; set('playing'); } });
  audio.addEventListener('waiting', () => { if (state === 'playing') set('loading'); });
  audio.addEventListener('error', lost);
  audio.addEventListener('ended', lost);
  // Paused from outside, such as the lock screen of a phone: a live stream has nothing to resume.
  audio.addEventListener('pause', () => { if (busy() && audio.paused && !audio.ended && audio.hasAttribute('src')) stop(); });
  button.addEventListener('click', () => { turn++; if (busy()) stop(); else { set('loading'); open(); } });
  volume.addEventListener('input', () => { audio.volume = volume.value; });
  draw();

  return {
    stop() { turn++; stop(); },
    /** Fresh data about the stream. */
    update(next) {
      if (next.name) name = next.name;
      title = next.title || '';
      draw();
      if ('mediaSession' in navigator && busy()) navigator.mediaSession.metadata = new MediaMetadata({ title: title || name, artist: title ? name : '' });
    },
  };
}
