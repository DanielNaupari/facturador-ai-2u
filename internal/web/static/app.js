// Cambia de emisor al elegirlo en el selector (la CSP no permite JS en línea).
document.querySelectorAll("select[data-auto]").forEach((s) =>
  s.addEventListener("change", () => s.form.submit()),
);
