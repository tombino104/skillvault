"use strict";
// Applica subito tema e colore salvati, prima del disegno della pagina.
(function () {
  const r = document.documentElement;
  const get = (k, d) => { try { return localStorage.getItem(k) || d; } catch { return d; } };
  r.dataset.theme = get("sv-theme", "auto");
  r.dataset.accent = get("sv-accent", "blue");
})();
