(function () {
  try {
    var t = localStorage.getItem("hoard-theme");
    var dark = t !== "light" && (t !== "system" || window.matchMedia("(prefers-color-scheme: dark)").matches);
    var r = document.documentElement;
    r.classList.toggle("dark", dark);
    r.style.colorScheme = dark ? "dark" : "light";
  } catch (_) {
    document.documentElement.classList.add("dark");
    document.documentElement.style.colorScheme = "dark";
  }
})();
