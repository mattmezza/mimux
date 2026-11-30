// SPDX-License-Identifier: AGPL-3.0-only
(() => {
  if (CSS.supports("field-sizing", "content")) return;

  const selector = "textarea[data-autogrow]";
  const widths = new WeakMap();
  function resize(field) {
    if (!field.clientWidth) return;
    field.style.height = "auto";
    field.style.height = `${field.scrollHeight + field.offsetHeight - field.clientHeight}px`;
  }

  const observer = new ResizeObserver((entries) => {
    for (const { target, contentRect } of entries) {
      if (widths.get(target) === contentRect.width) continue;
      widths.set(target, contentRect.width);
      resize(target);
    }
  });
  function visit(root, callback) {
    if (root.matches?.(selector)) callback(root);
    for (const field of root.querySelectorAll?.(selector) ?? []) callback(field);
  }

  document.addEventListener("input", (event) => {
    if (event.target.matches(selector)) resize(event.target);
  });
  document.addEventListener("htmx:load", (event) => visit(event.detail.elt, (field) => observer.observe(field)));
  document.addEventListener("htmx:beforeCleanupElement", (event) => visit(event.detail.elt, (field) => observer.unobserve(field)));
  document.addEventListener("htmx:historyRestore", () => visit(document, (field) => observer.observe(field)));
  visit(document, (field) => observer.observe(field));
})();
