"use strict";

const area = document.getElementById("content");
const editor = document.getElementById("editor");
if (area && editor && window.CodeMirror) {
  const cm = CodeMirror.fromTextArea(area, {
    mode: editor.elements.path.value.endsWith(".md") ? "markdown" : null,
    lineNumbers: true,
    lineWrapping: true,
    readOnly: area.readOnly,
  });
  const save = document.getElementById("save");
  let dirty = false;
  if (save) save.disabled = true;
  cm.on("change", () => {
    dirty = true;
    if (save) save.disabled = false;
  });
  editor.addEventListener("submit", () => (dirty = false));
  window.addEventListener("beforeunload", (e) => dirty && e.preventDefault());
  // Ctrl/Cmd + S salva una nuova versione.
  document.addEventListener("keydown", (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
      e.preventDefault();
      if (dirty) {
        cm.save();
        editor.requestSubmit();
      }
    }
  });
}

document.addEventListener("submit", (e) => {
  const msg = e.target.dataset.confirm;
  if (msg && !confirm(msg)) e.preventDefault();
});

document.querySelector("[data-back]")?.addEventListener("click", (e) => {
  e.preventDefault();
  history.back();
});

// "/" porta alla ricerca.
document.addEventListener("keydown", (e) => {
  const t = e.target;
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
  if (t.closest("input, textarea, select, .CodeMirror")) return;
  const box = document.querySelector('input[type="search"]');
  if (box) {
    e.preventDefault();
    box.focus();
  }
});

// Aspetto: tema e colore restano nel browser.
const root = document.documentElement;
function mark() {
  document.querySelectorAll("[data-theme-set]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.themeSet === root.dataset.theme)));
  document.querySelectorAll("[data-accent-set]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.accentSet === root.dataset.accent)));
}
document.addEventListener("click", (e) => {
  const b = e.target.closest("[data-theme-set], [data-accent-set]");
  if (b) {
    const [attr, key] = b.dataset.themeSet ? ["theme", "sv-theme"] : ["accent", "sv-accent"];
    root.dataset[attr] = b.dataset.themeSet || b.dataset.accentSet;
    try { localStorage.setItem(key, root.dataset[attr]); } catch {}
    mark();
  } else if (!e.target.closest(".menu")) {
    document.querySelector(".menu")?.removeAttribute("open");
  }
});
mark();
