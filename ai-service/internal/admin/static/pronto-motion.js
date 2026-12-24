// fallow-ignore-file unused-file -- loaded by layout.html, embedded with go:embed
// The shared movement rules of Pronto, for what styles alone cannot do. The
// styles are in motion.html. Loaded before admin.js, which calls prontoMotion;
// both work without the other.
// Rules: movement shows what changed and never holds anybody up: nothing waits
// for it to end. Who asks their device for less motion sees the same changes,
// marked by colour and standing still. Text and numbers are always the true
// ones at once.
'use strict';
(() => {
  const less = matchMedia('(prefers-reduced-motion: reduce)');
  const easing = 'cubic-bezier(.2, .8, .2, 1)';
  const play = (node, frames, duration) => {
    if (less.matches || document.hidden) return;
    node.animate(frames, { duration, easing });
  };

  // Something that was not there a moment ago.
  const enter = (node) => play(node, [{ opacity: 0, transform: 'translateY(8px)' }, { opacity: 1, transform: 'none' }], 240);
  // A number or a mark that is another one now.
  const pop = (node) => play(node, [{ transform: 'scale(1)' }, { transform: 'scale(1.3)', offset: 0.4 }, { transform: 'scale(1)' }], 360);
  // A row to look at. The colour stays a moment, also without movement.
  const tint = (node) => {
    node.classList.add('changed');
    setTimeout(() => {
      const { backgroundColor, boxShadow } = getComputedStyle(node);
      node.classList.remove('changed');
      play(node, [{ backgroundColor, boxShadow, offset: 0 }], 320);
    }, 1800);
  };
  // Runs change() and lets each row slide from where it was to where it is.
  const move = (list, change) => {
    const rows = () => [...list().children].slice(0, 40);
    const was = new Map(rows().map((row) => [row, row.getBoundingClientRect().top]));
    change();
    for (const row of rows()) {
      const by = was.has(row) ? was.get(row) - row.getBoundingClientRect().top : 0;
      if (by) slide(row, by);
    }
  };
  const slide = (row, by) => {
    row.classList.toggle('rising', by > 0); // over the others, whose names stay readable
    setTimeout(() => row.classList.remove('rising'), 240);
    play(row, [{ transform: `translateY(${by}px)` }, { transform: 'none' }], 220);
  };
  window.prontoMotion = Object.freeze({ enter, pop, tint, move });

  // The browser fades from one page to the next (motion.html). When a form
  // brings the same page back, often scrolled elsewhere, both would shine
  // through each other for a moment, so that one is drawn at once.
  // On the way back the browser may not say which page comes: then it fades.
  const pathOf = (address) => new URL(address || 'about:blank').pathname;
  const isThisPage = (activation) => Boolean(activation) && pathOf(activation.entry.url) === location.pathname;
  window.addEventListener('pageswap', (event) => {
    if (event.viewTransition && isThisPage(event.activation)) event.viewTransition.skipTransition();
  });

  // The button somebody pressed says that it works until the next page is there.
  // Not the small switches for theme and language (.seg), nor a form that has
  // its own words for it (data-busy).
  const worksLong = (button) => button.form.method === 'post' && !button.closest('.seg, form[data-busy]');
  const working = (on) => (button) => button.classList.toggle('working', on);
  window.addEventListener('submit', (event) => {
    const button = event.submitter;
    if (event.defaultPrevented || !button || !worksLong(button)) return;
    working(true)(button);
    setTimeout(working(false), 20000, button); // an answer that is a file leaves the page as it is
  });
  window.addEventListener('pageshow', () => document.querySelectorAll('button.working').forEach(working(false)));

  // data-mark="NAME" is something that a form of this page may change: a row,
  // a count. What it says is kept while the form is on its way; on the page
  // with the answer (data-flash) whatever says something else is marked.
  const key = 'pronto-marks';
  const inTab = (work) => {
    try { return work(sessionStorage); } catch { return null; /* storage blocked or full */ }
  };
  const marked = () => [...document.querySelectorAll('[data-mark]')];
  const saying = (node) => node.textContent.replace(/\s+/g, ' ').trim();
  // A row further down is coloured when somebody scrolls to it.
  const onSight = new IntersectionObserver((seen) => {
    for (const { target } of seen.filter((one) => one.isIntersecting)) {
      onSight.unobserve(target);
      tint(target);
    }
  }, { threshold: 0.5 });
  const show = (node) => {
    const number = node.querySelector('.stat-num');
    if (number) pop(number); else onSight.observe(node);
  };
  const before = inTab((tab) => JSON.parse(tab.getItem(key))) || {};
  inTab((tab) => tab.removeItem(key));
  if (before.path === location.pathname && document.querySelector('[data-flash]')) {
    marked().filter((node) => node.dataset.mark in before.said && before.said[node.dataset.mark] !== saying(node)).forEach(show);
  }
  window.addEventListener('submit', (event) => {
    if (event.defaultPrevented || !marked().length || event.target.getAttribute('action') !== location.pathname) return;
    const said = Object.fromEntries(marked().map((node) => [node.dataset.mark, saying(node)]));
    inTab((tab) => tab.setItem(key, JSON.stringify({ path: location.pathname, said })));
  });

  // The moving colour behind the sign-in card, and the button that stops it.
  // The choice is kept on this device.
  const still = 'pronto-still';
  const onDevice = (work) => {
    try { return work(localStorage); } catch { return null; /* storage blocked */ }
  };
  const setUpAura = (stop) => {
    const root = document.documentElement.classList, pause = stop.textContent;
    const draw = (stopped) => {
      root.toggle('aura-still', stopped); // stays where it is, and goes on from there
      stop.textContent = stopped ? stop.dataset.play : pause;
    };
    root.add('aura-moves');
    draw(onDevice((device) => device.getItem(still)) === '1');
    stop.hidden = false;
    stop.addEventListener('click', () => {
      const stopped = !root.contains('aura-still');
      draw(stopped);
      onDevice((device) => (stopped ? device.setItem(still, '1') : device.removeItem(still)));
    });
  };
  document.querySelectorAll('.aura-stop').forEach(setUpAura);
})();
