// Colour follows the mount, not its rank. A mount keeps its slot for the whole
// browser session; a slot is only handed over when its owner left the chart.
import { session } from './store.js';

const SLOTS = 4;
const OTHER = 'var(--muted)';
let map = session.get('colors') || {};

/** Give every charted mount a slot (paths in API order). */
export function assign(paths) {
  const shown = paths.filter(p => p !== '*other').slice(0, SLOTS);
  const next = { ...map };
  for (const path of shown) {
    if (path in next) continue;
    let slot = [0, 1, 2, 3].find(n => !Object.values(next).includes(n));
    if (slot === undefined) {
      const old = Object.keys(next).find(p => !shown.includes(p));
      slot = next[old];
      delete next[old];
    }
    next[path] = slot;
  }
  map = next;
  session.set('colors', map);
}
export const slotOf = path => path in map ? map[path] : SLOTS;
export const colorOf = path => path in map ? `var(--s${map[path] + 1})` : OTHER;
/** Order of the layers: the colour set is checked for neighbours in this order. */
export const bySlot = (a, b) => slotOf(a.path) - slotOf(b.path);
