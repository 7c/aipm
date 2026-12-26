// Applies saved choices before first paint, so the page does not flash.
// - Light or dark: "system" (or nothing saved) follows the OS. Opening any page with
//   ?theme=dark, ?theme=light or ?theme=system saves that choice first.
// - Colour theme: the app caches the look, the colours of the global theme and of each project's
//   own theme here; the cache is refreshed from the server once the app has loaded. The look
//   itself is on the page as the server sent it; colours of the other look do not fit it.
(function () {
  try {
    var asked = new URLSearchParams(location.search).get("theme");
    if (asked === "light" || asked === "dark") localStorage.setItem("aipm.theme", asked);
    if (asked === "system") localStorage.removeItem("aipm.theme");
    var t = localStorage.getItem("aipm.theme");
    if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;

    var cache = JSON.parse(localStorage.getItem("aipm.colours") || "null");
    if (cache) {
      if (cache.look !== document.documentElement.dataset.look) return;
      var m = location.pathname.match(/^\/p\/([^/]+)/);
      var pick = (m && cache.projects && cache.projects[m[1]]) || cache.global;
      if (pick && pick.vars) {
        for (var k in pick.vars) document.documentElement.style.setProperty(k, pick.vars[k]);
        document.documentElement.dataset.palette = pick.name;
      }
    }
  } catch (e) {}
})();
