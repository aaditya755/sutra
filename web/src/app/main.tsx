import React from "react";
import ReactDOM from "react-dom/client";
import "@fontsource-variable/inter";
import "@fontsource-variable/space-grotesk";
import "@fontsource/jetbrains-mono/400.css";
import "@fontsource/jetbrains-mono/500.css";
import "@fontsource/noto-sans-devanagari/devanagari-600.css";
import App from "./App";
import "../styles/global.css";

// A tab opened before a deployment can reference a route chunk that was replaced.
window.addEventListener("vite:preloadError", event => {
  const key = "sutra-console-chunk-reload";
  try {
    if (Date.now() - Number(sessionStorage.getItem(key)) < 60_000) return;
    sessionStorage.setItem(key, String(Date.now()));
  } catch { return; } // The route error screen offers manual recovery.
  event.preventDefault();
  window.location.reload();
});

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
