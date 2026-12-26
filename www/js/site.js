const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
const languageToggle = document.querySelector(".language");
const languagePreference = "openvos-site-language";
const translations = [
  ...Array.from(document.querySelectorAll("[data-i18n]"), (element) => ({
    element, key: element.dataset.i18n, original: element.textContent,
  })),
  ...Array.from(document.querySelectorAll("[data-i18n-label]"), (element) => ({
    element, key: element.dataset.i18nLabel, attribute: "aria-label", original: element.getAttribute("aria-label"),
  })),
  ...Array.from(document.querySelectorAll("[data-i18n-role]"), (element) => ({
    element, key: element.dataset.i18nRole, attribute: "aria-roledescription", original: element.getAttribute("aria-roledescription"),
  })),
  ...[
    ["meta[name='description']", "description"],
    ["meta[property='og:title']", "title"],
    ["meta[property='og:description']", "socialDescription"],
  ].map(([selector, key]) => {
    const element = document.querySelector(selector);
    return { element, key, attribute: "content", original: element.content };
  }),
  { element: document.querySelector("title"), key: "title", original: document.title },
];

function preferredLanguage() {
  const query = new URLSearchParams(window.location.search).get("lang");
  if (query === "en" || query === "zh-CN") return query;

  try {
    return localStorage.getItem(languagePreference) === "en" ? "en" : "zh-CN";
  } catch {
    return "zh-CN";
  }
}

function applyLanguage(language) {
  const english = language === "en";
  document.documentElement.lang = language;

  for (const { element, key, attribute, original } of translations) {
    const value = english ? siteEnglish[key] : original;
    if (attribute) element.setAttribute(attribute, value);
    else element.textContent = value;
  }

  languageToggle.lang = english ? "zh-CN" : "en";
  languageToggle.textContent = english ? "中文" : "EN";
  languageToggle.setAttribute("aria-label", english ? "切换到简体中文" : "Switch to English");
}

function setupNavigation() {
  const menu = document.querySelector(".menu-toggle");
  const nav = document.querySelector(".site-nav");
  const items = Array.from(nav.querySelectorAll("a"));
  const mobile = window.matchMedia("(max-width: 880px)");

  function showMenu(open) {
    menu.setAttribute("aria-expanded", String(open));
    nav.classList.toggle("is-open", open);
  }

  nav.classList.add("is-enhanced");
  menu.hidden = false;
  menu.addEventListener("click", () => showMenu(menu.getAttribute("aria-expanded") === "false"));
  nav.addEventListener("click", (event) => {
    if (event.target.closest("a")) showMenu(false);
  });
  document.addEventListener("click", (event) => {
    if (!event.target.closest(".header-inner")) showMenu(false);
  });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || menu.getAttribute("aria-expanded") !== "true") return;
    showMenu(false);
    menu.focus();
  });
  mobile.addEventListener("change", () => showMenu(false));

  if (!("IntersectionObserver" in window)) return;
  const sections = items.map((item) => document.querySelector(item.hash));
  let observer;

  function watchSections() {
    observer?.disconnect();
    // 只观察固定导航下方的一条水平线，避免相邻栏目同时高亮。
    const marker = Math.min(120, window.innerHeight - 1);
    const bottom = window.innerHeight - marker - 1;
    observer = new IntersectionObserver(() => {
      const current = sections.findIndex((section) => {
        const bounds = section.getBoundingClientRect();
        return bounds.top <= marker && bounds.bottom > marker;
      });
      items.forEach((item, index) => {
        if (index === current) item.setAttribute("aria-current", "location");
        else item.removeAttribute("aria-current");
      });
    }, { rootMargin: `-${marker}px 0px -${bottom}px 0px` });
    sections.forEach((section) => observer.observe(section));
  }

  watchSections();
  window.addEventListener("resize", watchSections);
}

function setupCarousel() {
  const hero = document.querySelector(".hero");
  const stage = hero.querySelector(".slides");
  const slides = Array.from(hero.querySelectorAll(".slide"));
  const controls = hero.querySelector(".hero-controls");
  const selectors = Array.from(controls.querySelectorAll(".slide-button"));
  const previous = controls.querySelector(".slide-prev");
  const next = controls.querySelector(".slide-next");
  const play = controls.querySelector(".slide-play");
  const announcement = controls.querySelector(".slide-announcement");
  const duration = 7500;
  let active = 0;
  let timer;
  let enabled = !reducedMotion.matches;
  let inView = hero.getBoundingClientRect().bottom > 0;
  let hovered = false;
  let hasFocus = false;
  let touchStart;

  function updatePlayLabel() {
    const english = document.documentElement.lang === "en";
    const action = enabled ?
      (english ? siteEnglish.pause : "暂停自动轮播") :
      (english ? siteEnglish.play : "开始自动轮播");
    play.setAttribute("aria-label", action);
    play.classList.toggle("is-paused", !enabled);
  }

  function schedule() {
    window.clearTimeout(timer);
    const playing = enabled && inView && !document.hidden && !hovered && !hasFocus;
    hero.classList.toggle("is-playing", playing);
    if (playing) timer = window.setTimeout(() => selectSlide(active + 1), duration);
  }

  function selectSlide(index, userInitiated = false) {
    const selected = (index + slides.length) % slides.length;
    if (selected === active) return;

    if (slides[active].contains(document.activeElement)) {
      selectors[selected].focus({ preventScroll: true });
    }

    slides[active].classList.remove("is-active");
    slides[active].inert = true;
    selectors[active].removeAttribute("aria-current");
    active = selected;
    slides[active].classList.add("is-active");
    slides[active].inert = false;
    selectors[active].setAttribute("aria-current", "true");
    if (userInitiated) announcement.textContent = selectors[active].textContent;
    schedule();
  }

  selectors.forEach((button, index) => button.addEventListener("click", () => selectSlide(index, true)));
  previous.addEventListener("click", () => selectSlide(active - 1, true));
  next.addEventListener("click", () => selectSlide(active + 1, true));
  play.addEventListener("click", () => {
    enabled = !enabled;
    if (enabled) hasFocus = false;
    updatePlayLabel();
    schedule();
  });

  hero.addEventListener("keydown", (event) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    selectSlide(active + (event.key === "ArrowRight" ? 1 : -1), true);
    if (event.target.classList.contains("slide-button")) selectors[active].focus();
  });
  hero.addEventListener("focusin", (event) => {
    hasFocus = stage.contains(event.target) || event.target.matches(":focus-visible");
    schedule();
  });
  hero.addEventListener("focusout", (event) => {
    if (hero.contains(event.relatedTarget)) return;
    hasFocus = false;
    schedule();
  });
  stage.addEventListener("pointerenter", (event) => {
    if (event.pointerType !== "mouse") return;
    hovered = true;
    schedule();
  });
  stage.addEventListener("pointerleave", () => {
    hovered = false;
    schedule();
  });
  stage.addEventListener("touchstart", (event) => {
    touchStart = event.touches.length === 1 ? event.touches[0] : null;
  }, { passive: true });
  stage.addEventListener("touchend", (event) => {
    if (!touchStart) return;
    const x = event.changedTouches[0].clientX - touchStart.clientX;
    const y = event.changedTouches[0].clientY - touchStart.clientY;
    touchStart = null;
    if (Math.abs(x) > 48 && Math.abs(x) > Math.abs(y) * 1.5) {
      selectSlide(active + (x < 0 ? 1 : -1), true);
    }
  }, { passive: true });
  stage.addEventListener("touchcancel", () => { touchStart = null; }, { passive: true });

  if ("IntersectionObserver" in window) {
    new IntersectionObserver(([entry]) => {
      inView = entry.isIntersecting;
      schedule();
    }, { threshold: 0.25 }).observe(hero);
  }
  reducedMotion.addEventListener("change", (event) => {
    if (event.matches) enabled = false;
    updatePlayLabel();
    schedule();
  });
  document.addEventListener("visibilitychange", schedule);
  hero.style.setProperty("--slide-duration", duration + "ms");
  controls.hidden = false;
  updatePlayLabel();
  schedule();
  return updatePlayLabel;
}

function setupReveals() {
  if (!("IntersectionObserver" in window) || reducedMotion.matches) return;

  const observer = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue;
      entry.target.classList.add("is-visible");
      observer.unobserve(entry.target);
    }
  }, { rootMargin: "0px 0px -40px 0px" });

  for (const element of document.querySelectorAll(".reveal, .reveal-phrase")) {
    if (element.getBoundingClientRect().top < window.innerHeight) continue;
    element.classList.add("is-staged");
    observer.observe(element);
  }

  document.addEventListener("focusin", (event) => {
    const element = event.target.closest(".reveal.is-staged");
    if (element) element.classList.add("is-visible");
  });
}

applyLanguage(preferredLanguage());
setupNavigation();
const updatePlayLabel = setupCarousel();
setupReveals();
languageToggle.hidden = false;

languageToggle.addEventListener("click", () => {
  const language = document.documentElement.lang === "en" ? "zh-CN" : "en";
  applyLanguage(language);
  updatePlayLabel();

  try {
    localStorage.setItem(languagePreference, language);
  } catch {
    // 无法使用本地存储时，本次切换仍然生效。
  }

  const url = new URL(window.location.href);
  url.searchParams.set("lang", language);
  try {
    history.replaceState(null, "", url.href);
  } catch {
    // 某些浏览器限制本地文件更改地址。
  }
});
