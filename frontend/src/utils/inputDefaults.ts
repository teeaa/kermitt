/**
 * Disables macOS WKWebView autocorrect, autocapitalize, and spellcheck on all
 * text inputs and textareas globally, while allowing custom previous-value history
 * suggestions.
 */

const TEXT_INPUT_TYPES = new Set([
  "",
  "text",
  "search",
  "url",
  "email",
  "tel",
]);

function disableAutocorrectOnElement(el: Element): void {
  if (el instanceof HTMLInputElement) {
    const t = (el.getAttribute("type") || "text").toLowerCase();
    if (!TEXT_INPUT_TYPES.has(t)) return;
    el.setAttribute("autocorrect", "off");
    el.setAttribute("autocapitalize", "off");
    el.setAttribute("spellcheck", "false");
    el.spellcheck = false;
  } else if (el instanceof HTMLTextAreaElement) {
    el.setAttribute("autocorrect", "off");
    el.setAttribute("autocapitalize", "off");
    el.setAttribute("spellcheck", "false");
    el.spellcheck = false;
  }
}

function scanSubtree(root: ParentNode): void {
  if (root instanceof Element) {
    disableAutocorrectOnElement(root);
  }
  const nodes = root.querySelectorAll?.("input, textarea");
  if (!nodes) return;
  for (let i = 0; i < nodes.length; i++) {
    disableAutocorrectOnElement(nodes[i]);
  }
}

let observerInstalled = false;

export function installNoAutocorrectObserver(): void {
  if (observerInstalled || typeof document === "undefined") return;
  observerInstalled = true;

  // Apply to any already-present inputs
  if (document.body) {
    scanSubtree(document.body);
  }

  // Ensure dynamically focused inputs never get macOS autocorrect
  document.addEventListener(
    "focusin",
    (e) => {
      if (e.target instanceof Element) {
        disableAutocorrectOnElement(e.target);
      }
    },
    true
  );

  // Watch for newly mounted React inputs/modals
  if (typeof MutationObserver !== "undefined") {
    const observer = new MutationObserver((mutations) => {
      for (const m of mutations) {
        for (let i = 0; i < m.addedNodes.length; i++) {
          const node = m.addedNodes[i];
          if (node instanceof Element) {
            scanSubtree(node);
          }
        }
      }
    });
    const target = document.documentElement || document.body;
    if (target) {
      observer.observe(target, { childList: true, subtree: true });
    }
  }
}
