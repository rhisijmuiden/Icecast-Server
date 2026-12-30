// Browser storage that never throws (private windows, blocked storage).
const wrap = area => ({
  get(key) { try { return JSON.parse(window[area].getItem('icp.' + key)); } catch { return null; } },
  set(key, value) {
    try {
      if (value === null) window[area].removeItem('icp.' + key);
      else window[area].setItem('icp.' + key, JSON.stringify(value));
    } catch { /* not remembered, nothing breaks */ }
  },
});
export const local = wrap('localStorage');
export const session = wrap('sessionStorage');
