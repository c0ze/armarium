// The content and links work without JavaScript. Enhance the setup switcher,
// copy controls, theme toggle, language picker, and cross-site preferences
// only after the page has loaded.
(() => {
  const root = document.documentElement;
  // Dark is Armarium's default; the system turns it to parchment only when it asks for light.
  const lightMq = window.matchMedia('(prefers-color-scheme: light)');
  const metaTheme = document.querySelector('meta[name="theme-color"]');
  const metaDescription = document.querySelector('meta[name="description"]');

  const LOCALES = {
    en: { label: 'EN', file: null },
    ja: { label: 'JA', file: 'locales/ja.json' },
    tr: { label: 'TR', file: 'locales/tr.json' },
    es: { label: 'ES', file: 'locales/es.json' },
    pt: { label: 'PT', file: 'locales/pt.json' },
    de: { label: 'DE', file: 'locales/de.json' },
    fr: { label: 'FR', file: 'locales/fr.json' },
    it: { label: 'IT', file: 'locales/it.json' },
    zh: { label: 'ZH', file: 'locales/zh.json' },
    ru: { label: 'RU', file: 'locales/ru.json' },
    fi: { label: 'FI', file: 'locales/fi.json' },
    sv: { label: 'SV', file: 'locales/sv.json' },
    nb: { label: 'NO', file: 'locales/nb.json' }
  };

  let currentLang = Object.prototype.hasOwnProperty.call(LOCALES, window.__armariumLang)
    ? window.__armariumLang
    : (Object.prototype.hasOwnProperty.call(LOCALES, root.lang) ? root.lang : 'en');
  let applySeq = 0;

  // Capture inline English strings once so switching back to 'en' needs zero network fetch.
  const enStrings = {
    label: 'EN',
    pageTitle: document.title,
    metaDescription: metaDescription ? metaDescription.getAttribute('content') || '' : '',
    copySuccess: 'Copied to clipboard.',
    copyFailed: 'Copy unavailable. Select the command and copy it manually.'
  };
  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    if (key && !(key in enStrings)) enStrings[key] = el.textContent;
  });
  document.querySelectorAll('[data-i18n-html]').forEach((el) => {
    const key = el.getAttribute('data-i18n-html');
    if (key && !(key in enStrings)) enStrings[key] = el.innerHTML;
  });
  document.querySelectorAll('[data-i18n-aria]').forEach((el) => {
    const key = el.getAttribute('data-i18n-aria');
    if (key && !(key in enStrings)) enStrings[key] = el.getAttribute('aria-label') || '';
  });

  const localeCache = { en: enStrings };
  let copyMessages = {
    success: enStrings.copySuccess,
    failed: enStrings.copyFailed
  };

  // ===== CROSS-SITE FAMILY LINKS =====
  function syncFamilyLinks() {
    const themeParam = root.dataset.theme || 'auto';
    document.querySelectorAll('a[data-reader]').forEach((link) => {
      try {
        const url = new URL(link.href);
        url.pathname = currentLang === 'en' ? '/' : `/${currentLang}/`;
        if (currentLang === 'en') url.searchParams.set('lang', 'en');
        else url.searchParams.delete('lang');
        url.searchParams.set('theme', themeParam);
        link.href = url.toString();
      } catch {}
    });
    document.querySelectorAll('a[data-site]').forEach((link) => {
      try {
        const url = new URL(link.href);
        url.searchParams.set('lang', currentLang);
        url.searchParams.set('theme', themeParam);
        link.href = url.toString();
      } catch {}
    });
  }

  // ===== THEME TOGGLE =====
  const themeToggle = document.querySelector('.theme-toggle');

  function getSystemTheme() {
    return lightMq.matches ? 'light' : 'dark';
  }

  function getStoredTheme() {
    try { return localStorage.getItem('skrivist-theme'); } catch { return null; }
  }

  function syncThemeUI() {
    const active = root.dataset.theme || getSystemTheme();
    const isDark = active === 'dark';
    if (themeToggle) {
      themeToggle.setAttribute('aria-pressed', String(isDark));
    }
    if (metaTheme) {
      metaTheme.setAttribute('content', isDark ? '#17191a' : '#f3eee3');
    }
  }

  syncThemeUI();

  if (themeToggle) {
    themeToggle.addEventListener('click', () => {
      const current = root.dataset.theme || getSystemTheme();
      const next = current === 'dark' ? 'light' : 'dark';
      root.dataset.theme = next;
      try { localStorage.setItem('skrivist-theme', next); } catch {}
      syncThemeUI();
      syncFamilyLinks();
    });
  }

  const onSystemThemeChange = () => {
    if (!getStoredTheme()) {
      delete root.dataset.theme;
    }
    syncThemeUI();
    syncFamilyLinks();
  };
  if (lightMq.addEventListener) {
    lightMq.addEventListener('change', onSystemThemeChange);
  } else if (lightMq.addListener) {
    lightMq.addListener(onSystemThemeChange);
  }

  // ===== LOCALIZATION =====
  const picker = document.getElementById('langPicker');
  const pickerBtn = picker ? picker.querySelector('.lang-picker-btn') : null;
  const langLabelEl = document.getElementById('langLabel');
  const langOptions = picker ? [...picker.querySelectorAll('.lang-option')] : [];

  function renderStrings(lang, strings) {
    document.querySelectorAll('[data-i18n]').forEach((el) => {
      const key = el.getAttribute('data-i18n');
      if (key && strings[key] !== undefined) {
        el.textContent = strings[key];
      }
    });
    document.querySelectorAll('[data-i18n-html]').forEach((el) => {
      const key = el.getAttribute('data-i18n-html');
      if (key && strings[key] !== undefined) {
        el.innerHTML = strings[key];
      }
    });
    document.querySelectorAll('[data-i18n-aria]').forEach((el) => {
      const key = el.getAttribute('data-i18n-aria');
      if (key && strings[key] !== undefined) {
        el.setAttribute('aria-label', strings[key]);
        if (el.hasAttribute('title')) el.setAttribute('title', strings[key]);
      }
    });

    if (strings.pageTitle) document.title = strings.pageTitle;
    if (metaDescription && strings.metaDescription) {
      metaDescription.setAttribute('content', strings.metaDescription);
    }
    if (langLabelEl) {
      langLabelEl.textContent = strings.label || LOCALES[lang].label;
    }

    copyMessages = {
      success: strings.copySuccess || enStrings.copySuccess,
      failed: strings.copyFailed || enStrings.copyFailed
    };

    langOptions.forEach((opt) => {
      const selected = opt.getAttribute('data-lang') === lang;
      opt.classList.toggle('active', selected);
      opt.setAttribute('aria-checked', String(selected));
    });

    root.lang = lang;
    currentLang = lang;
    syncFamilyLinks();
    root.classList.remove('i18n-pending');
  }

  async function loadLocale(lang) {
    if (localeCache[lang]) return localeCache[lang];
    const entry = LOCALES[lang];
    if (!entry || !entry.file) return enStrings;
    const early = lang === window.__armariumLang ? await window.__armariumLocale : null;
    if (early) {
      localeCache[lang] = early;
      return early;
    }
    const response = await fetch(entry.file);
    if (!response.ok) throw new Error(`Failed to load ${entry.file}`);
    const data = await response.json();
    localeCache[lang] = data;
    return data;
  }

  async function applyLang(lang, persist = false) {
    if (!Object.prototype.hasOwnProperty.call(LOCALES, lang)) return;
    const seq = ++applySeq;
    try {
      const strings = await loadLocale(lang);
      if (seq !== applySeq) return;
      renderStrings(lang, strings);
      if (persist) {
        try { localStorage.setItem('skrivist-lang', lang); } catch {}
      }
    } catch {
      if (seq !== applySeq) return;
      if (lang !== 'en') {
        renderStrings('en', enStrings);
      }
    }
  }

  // ===== LANGUAGE PICKER INTERACTION =====
  if (picker && pickerBtn) {
    function setPickerOpen(open) {
      picker.classList.toggle('open', open);
      pickerBtn.setAttribute('aria-expanded', String(open));
    }

    function closePicker(restoreFocus) {
      setPickerOpen(false);
      if (restoreFocus) pickerBtn.focus();
    }

    function activeOption() {
      return picker.querySelector('.lang-option.active') || langOptions[0];
    }

    function focusOption(delta) {
      const idx = langOptions.indexOf(document.activeElement);
      if (idx === -1) {
        activeOption()?.focus();
        return;
      }
      langOptions[(idx + delta + langOptions.length) % langOptions.length].focus();
    }

    pickerBtn.addEventListener('click', (event) => {
      event.stopPropagation();
      setPickerOpen(!picker.classList.contains('open'));
    });

    langOptions.forEach((option) => {
      option.addEventListener('click', (event) => {
        event.stopPropagation();
        const chosen = option.getAttribute('data-lang');
        if (chosen) applyLang(chosen, true);
        closePicker(true);
      });
    });

    picker.addEventListener('keydown', (event) => {
      const open = picker.classList.contains('open');
      const onToggle = event.target === pickerBtn;
      if (event.key === 'Escape' && open) {
        event.preventDefault();
        closePicker(true);
      } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        if (!open) setPickerOpen(true);
        focusOption(event.key === 'ArrowDown' ? 1 : -1);
      } else if ((event.key === 'Enter' || event.key === ' ') && onToggle && !open) {
        event.preventDefault();
        setPickerOpen(true);
        activeOption()?.focus();
      } else if ((event.key === 'Home' || event.key === 'End') && open) {
        event.preventDefault();
        langOptions[event.key === 'Home' ? 0 : langOptions.length - 1]?.focus();
      }
    });

    picker.addEventListener('focusout', (event) => {
      if (!picker.contains(event.relatedTarget)) setPickerOpen(false);
    });

    document.addEventListener('click', () => {
      setPickerOpen(false);
    });
  }

  // Apply initial language (if non-English, fetches the locale JSON; if 'en', syncs links & state).
  if (currentLang !== 'en') {
    applyLang(currentLang, false);
  } else {
    renderStrings('en', enStrings);
  }

  // ===== SETUP TABS =====
  const tabs = [...document.querySelectorAll('.setup-tab')];
  const panels = tabs.map((tab) => document.getElementById(tab.dataset.panel));
  const tablist = document.querySelector('.setup-tabs');

  // styles.css stacks the tabs on a phone; the arrow keys follow the direction they are laid out in.
  const tabsStacked = () => getComputedStyle(tablist).flexDirection === 'column';

  // A command that runs past its terminal can be scrolled from the keyboard; one that fits is not a tab stop.
  function syncScrollFocus() {
    document.querySelectorAll('.code-block pre').forEach((pre) => {
      if (pre.scrollWidth > pre.clientWidth) pre.tabIndex = 0;
      else pre.removeAttribute('tabindex');
    });
  }

  function selectTab(index, focus = false) {
    tabs.forEach((tab, i) => {
      const selected = i === index;
      tab.classList.toggle('active', selected);
      tab.setAttribute('aria-selected', String(selected));
      tab.tabIndex = selected ? 0 : -1;
      panels[i].hidden = !selected;
    });
    syncScrollFocus();
    if (focus) tabs[index].focus();
  }

  if (tablist && tabs.length) {
    tablist.setAttribute('role', 'tablist');
    tabs.forEach((tab, index) => {
      tab.setAttribute('role', 'tab');
      tab.setAttribute('aria-controls', tab.dataset.panel);
      panels[index].setAttribute('role', 'tabpanel');
      panels[index].tabIndex = 0;
      tab.addEventListener('click', () => selectTab(index));
      tab.addEventListener('keydown', (event) => {
        let next;
        const stacked = tabsStacked();
        if (event.key === (stacked ? 'ArrowDown' : 'ArrowRight')) next = (index + 1) % tabs.length;
        if (event.key === (stacked ? 'ArrowUp' : 'ArrowLeft')) next = (index - 1 + tabs.length) % tabs.length;
        if (event.key === 'Home') next = 0;
        if (event.key === 'End') next = tabs.length - 1;
        if (next !== undefined) {
          event.preventDefault();
          selectTab(next, true);
        }
      });
    });
    selectTab(0);
    const syncTablist = () => {
      tablist.setAttribute('aria-orientation', tabsStacked() ? 'vertical' : 'horizontal');
      syncScrollFocus();
    };
    syncTablist();
    window.addEventListener('resize', syncTablist);
    document.fonts?.ready.then(syncScrollFocus);
  }

  // ===== CLIPBOARD COPY =====
  const status = document.querySelector('.copy-status');
  let statusTimer;
  let copiedButton;
  document.querySelectorAll('[data-copy]').forEach((button) => {
    if (!navigator.clipboard?.writeText) return;
    button.hidden = false;
    button.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(document.getElementById(button.dataset.copy).textContent);
        status.textContent = copyMessages.success;
        copiedButton?.classList.remove('copied');
        copiedButton = button;
        button.classList.add('copied');
      } catch {
        status.textContent = copyMessages.failed;
      }
      clearTimeout(statusTimer);
      statusTimer = setTimeout(() => {
        status.textContent = '';
        copiedButton?.classList.remove('copied');
      }, 3500);
    });
  });
})();
