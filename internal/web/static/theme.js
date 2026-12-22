"use strict";
// Applica subito tema, colore, testo e larghezze salvati, prima del disegno della pagina.
(function () {
  const r = document.documentElement;
  const get = (k, d) => { try { return localStorage.getItem(k) || d; } catch { return d; } };
  r.dataset.theme = get("sv-theme", "auto");
  r.dataset.accent = get("sv-accent", "brass");
  r.dataset.size = get("sv-size", "medium");
  for (const v of ["--w1", "--w2"]) {
    const px = parseInt(get("sv" + v, ""), 10);
    if (px > 100 && px < 800) r.style.setProperty(v, px + "px");
  }
  for (const k of ["nonav", "nolist", "full"]) if (get("sv-" + k, "") === "1") r.dataset[k] = "1";
})();
