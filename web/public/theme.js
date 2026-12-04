// Apply the saved theme before first paint without requiring inline scripts.
(function () {
  try {
    var stored = localStorage.getItem("sutra-console-theme");
    var dark = stored === "dark" || (stored !== "light" && matchMedia("(prefers-color-scheme: dark)").matches);
    document.documentElement.classList.toggle("dark", dark);
    document.documentElement.style.colorScheme = dark ? "dark" : "light";
  } catch (e) {}
})();
