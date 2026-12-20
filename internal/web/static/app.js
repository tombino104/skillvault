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
  let dirty = false;
  cm.on("change", () => (dirty = true));
  editor.addEventListener("submit", () => (dirty = false));
  window.addEventListener("beforeunload", (e) => dirty && e.preventDefault());
}

document.addEventListener("submit", (e) => {
  const msg = e.target.dataset.confirm;
  if (msg && !confirm(msg)) e.preventDefault();
});

document.querySelector("[data-back]")?.addEventListener("click", (e) => {
  e.preventDefault();
  history.back();
});
