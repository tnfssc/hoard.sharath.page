(function () {
  try {
    var t = localStorage.getItem("hoard-theme");
    var dark = t === "dark" || (t !== "light" && window.matchMedia("(prefers-color-scheme: dark)").matches);
    var r = document.documentElement;
    r.classList.toggle("dark", dark);
    r.style.colorScheme = dark ? "dark" : "light";
  } catch (_e) {
    /* storage blocked: keep light */
  }
})();
