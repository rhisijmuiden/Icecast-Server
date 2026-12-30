// Runs before first paint, so the page never flashes in the wrong theme.
(function () {
  var saved = null;
  try { saved = localStorage.getItem('icp.theme'); } catch (e) { /* storage can be blocked */ }
  var dark = saved ? saved.indexOf('dark') >= 0 : matchMedia('(prefers-color-scheme: dark)').matches;
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
})();
