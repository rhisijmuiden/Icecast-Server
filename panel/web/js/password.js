// Readable passwords and a simple strength estimate.
const WORDS = ('amber anchor apple arch arrow aspen atlas badge baker banjo basil beach berry birch blade blaze bloom bluff board boat bonus brass brave bread brick brook brush cabin cable camel canal candy canoe cargo cedar chalk charm chess chime cider clay cliff cloud clover coast cobra cocoa comet coral crane creek crisp crown cube curry daisy dance delta denim diner dough dove drift drum dune eagle earth echo elbow elder ember fable falcon fern ferry field finch flame flask flint float flora flute foam forge fossil frost fudge gable garden gecko ginger glass globe grain grape gravel grove guava guitar hammer harbor hazel heron hiker honey horse hotel igloo indigo iris island ivory jacket jelly jewel jolly judge juice jungle kayak kelp kettle kite koala ladder lagoon lake lantern laser lemon lilac linen lion lotus lunar magnet mango maple marble mast meadow medal melon metal mint mirror mocha moon moss motor nectar nest noble north novel oasis ocean olive onion opal orbit otter oyster paint panda paper pasta peach pearl pebble pepper piano pilot pine pixel planet plum polar pony poppy prism pulse quartz quiet quilt radar radio raven reef ridge river robin rocket rover ruby saddle sage salsa sand scout shell silver slate sleet smoke solar spark spice spring spruce stone storm sugar summit sunny swan table tango tempo thyme tiger toast topaz torch tower trail tulip tundra valley vanilla velvet violet violin wagon walnut water wave whale willow winter wolf yacht zebra').split(' ');

/** Unbiased random integer below n. */
function pick(n) {
  const buf = new Uint32Array(1), limit = Math.floor(2 ** 32 / n) * n;
  do crypto.getRandomValues(buf); while (buf[0] >= limit);
  return buf[0] % n;
}
/** Four words, one with a capital, and a number: about 45 bits, easy to read out loud. */
export function generate() {
  const words = [];
  while (words.length < 4) { const w = WORDS[pick(WORDS.length)]; if (!words.includes(w)) words.push(w); }
  const c = pick(4);
  words[c] = words[c][0].toUpperCase() + words[c].slice(1);
  words.splice(1 + pick(3), 0, String(10 + pick(90)));
  return words.join('-');
}
/** 0 empty, 1 too short, 2 weak, 3 reasonable, 4 strong */
export function strength(value) {
  if (!value) return 0;
  if (value.length < 10) return 1;
  const pool = [[/[a-z]/, 26], [/[A-Z]/, 26], [/\d/, 10], [/[^A-Za-z0-9]/, 20]].reduce((n, [re, add]) => n + (re.test(value) ? add : 0), 0);
  const plain = value.toLowerCase().replace(/hackme|password|wachtwoord|welkom|welcome|icecast|admin|source|relay|qwerty|12345\d*/g, 'x');
  const useful = Math.min(plain.length, new Set(plain).size * 1.8);
  const bits = useful * Math.log2(pool);
  return bits < 45 ? 2 : bits < 65 ? 3 : 4;
}
/** Same rule as the server: 10 to 128 printable ASCII characters, no spaces at the ends. */
export const valid = value => /^[\x20-\x7e]{10,128}$/.test(value) && value.trim() === value;
