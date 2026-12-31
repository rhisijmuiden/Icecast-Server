/* Starts a live stream without a long wait. Edge first collects a minute of sound when an <audio> element opens a
   live MP3 itself. Here the page fetches the stream and hands it over, which plays at once. Browsers and formats
   that cannot do this get the address, as usual.
   The panel has a copy (panel/web/js/live-audio.js), a test keeps both equal. */
const TYPES = { 'audio/mpeg': 'audio/mpeg', 'audio/mp3': 'audio/mpeg', 'audio/aac': 'audio/aac', 'audio/aacp': 'audio/aac' };
const BEHIND = 30;   // seconds of played sound to keep

// Safari has ManagedMediaSource and starts live streams well by itself.
const supported = () => 'MediaSource' in window && !('ManagedMediaSource' in window) && MediaSource.isTypeSupported('audio/mpeg');
const once = (target, name, signal) => new Promise((resolve, reject) => {
  if (signal.aborted) return reject(signal.reason);
  const stop = () => { target.removeEventListener(name, happened); reject(signal.reason); };
  const happened = () => { signal.removeEventListener('abort', stop); resolve(); };
  target.addEventListener(name, happened, { once: true });
  signal.addEventListener('abort', stop, { once: true });
});

/**
 * Plays the stream at url. Call it straight from the click, or the browser may refuse the sound.
 * The promise is that of audio.play(). Abort the signal to hang up; the caller clears the audio element.
 */
export function playLive(audio, url, signal) {
  if (!supported()) { audio.src = url; return audio.play(); }
  const media = new MediaSource(), address = URL.createObjectURL(media), opened = once(media, 'sourceopen', signal);
  const line = new AbortController(), begun = new AbortController();
  signal.addEventListener('abort', () => line.abort(signal.reason), { once: true });
  // A security policy can refuse this way. That is no error of the stream, so the page does not hear it.
  const refused = new Promise((_, reject) => audio.addEventListener('error', e => { e.stopImmediatePropagation(); reject(new Error('refused')); }, { capture: true, signal: begun.signal }));
  audio.src = address;
  const playing = audio.play();
  playing.catch(() => {});   // the caller gets this one below, unless the plain address takes over
  return Promise.race([start(), refused]).finally(() => { begun.abort(); URL.revokeObjectURL(address); }).then(() => playing, e => {
    line.abort();   // no second listener next to the plain address
    if (signal.aborted) throw e;
    audio.src = url;
    return audio.play();
  });

  async function start() {
    const [res] = await Promise.all([fetch(url, { cache: 'no-store', signal: line.signal }), opened]);
    const type = TYPES[(res.headers.get('Content-Type') || '').split(';')[0].trim().toLowerCase()];
    if (!res.ok || !res.body || !type || !MediaSource.isTypeSupported(type)) throw new Error('not for this player');
    const reader = res.body.getReader(), buffer = media.addSourceBuffer(type);
    await append(buffer, (await reader.read()).value || new Uint8Array());
    feed(reader, buffer).catch(() => {}).finally(() => {
      line.abort();
      if (!signal.aborted && media.readyState === 'open') media.endOfStream();   // the element says 'ended' after the last sound
    });
  }
  async function append(buffer, bytes) {
    const done = once(buffer, 'updateend', signal);
    done.catch(() => {});
    buffer.appendBuffer(bytes);
    await done;
    if (audio.error || media.readyState !== 'open') throw new Error('cannot read this stream');
  }
  async function feed(reader, buffer) {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return;
      const played = audio.currentTime - BEHIND;
      if (buffer.buffered.length && played - buffer.buffered.start(0) > BEHIND) {
        const gone = once(buffer, 'updateend', signal);
        buffer.remove(0, played);
        await gone;
      }
      await append(buffer, value);
    }
  }
}
