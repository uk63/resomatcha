(() => {
  const key = 'resomatcha-studio.theme';
  const root = document.documentElement;
  function apply(value) {
    root.dataset.theme = ['light', 'dark'].includes(value) ? value : 'auto';
  }
  try { apply(localStorage.getItem(key)); } catch { apply('auto'); }
  document.addEventListener('DOMContentLoaded', () => {
    const button = document.getElementById('theme');
    const system = matchMedia('(prefers-color-scheme: dark)');
    function next() {
      if (root.dataset.theme !== 'auto') return 'auto';
      return system.matches ? 'light' : 'dark';
    }
    function update() {
      root.dataset.appearance = root.dataset.theme === "auto"
        ? (system.matches ? "dark" : "light") : root.dataset.theme;
      const labels = {auto: 'Auto', light: 'Light', dark: 'Dark'};
      button.title = `Theme: ${labels[root.dataset.theme]}. Switch to ${labels[next()]}`;
      button.setAttribute('aria-label', button.title);
    }
    system.addEventListener('change', update);
    update();
    button.addEventListener('click', () => {
      apply(next());
      update();
      try { localStorage.setItem(key, root.dataset.theme); } catch { /* Session only */ }
    });
    window.addEventListener('storage', e => {
      if (e.key === key || e.key === null) {
        apply(e.newValue);
        update();
      }
    });
  });
})();
