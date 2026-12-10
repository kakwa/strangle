// Adds an "Open SVG in a new tab" button above every rendered Mermaid
// diagram. The button serializes the diagram SVG and opens it in a new
// tab, so large diagrams (e.g. the database schema) can be inspected at
// their intrinsic scale instead of being squeezed into the content column.

const CONTAINER_SELECTOR = '.docusaurus-mermaid-container';

function openSvgInNewTab(svg) {
  const source = new XMLSerializer().serializeToString(svg);
  const blob = new Blob([source], { type: 'image/svg+xml;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  window.open(url, '_blank', 'noopener');
  // Keep the blob URL alive long enough for the new tab to load it.
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}

function enhance(container) {
  const svg = container.querySelector('svg');
  if (!svg || container.dataset.mermaidStandalone) {
    return;
  }
  container.dataset.mermaidStandalone = 'true';

  const bar = document.createElement('div');
  bar.className = 'mermaid-standalone-bar';

  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'mermaid-standalone-button';
  button.title = 'Open the diagram in a new tab at its natural size';
  button.textContent = 'Open SVG in a new tab';
  button.addEventListener('click', () => openSvgInNewTab(svg));

  bar.appendChild(button);
  container.parentNode?.insertBefore(bar, container);
}

function enhanceAll() {
  document.querySelectorAll(CONTAINER_SELECTOR).forEach(enhance);
}

if (typeof window !== 'undefined' && typeof MutationObserver !== 'undefined') {
  // Mermaid renders asynchronously after hydration and pages change without
  // a full reload, so watch the DOM instead of running once on load.
  let queued = false;
  const queueEnhance = () => {
    if (queued) {
      return;
    }
    queued = true;
    queueMicrotask(() => {
      queued = false;
      enhanceAll();
    });
  };

  const start = () => {
    queueEnhance();
    new MutationObserver(queueEnhance).observe(document.body, {
      childList: true,
      subtree: true,
    });
  };

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}