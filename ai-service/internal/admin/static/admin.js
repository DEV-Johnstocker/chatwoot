// fallow-ignore-file unused-file -- loaded by layout.html, embedded with go:embed
// Small enhancements for the ai-service admin pages. Every page works
// without this file; it only adds Copy and Show password buttons, "are you sure?" checks, text previews,
// Enter-to-send, a "bot is replying" state in the test chat, folding menu groups and new messages in the Inbox.
// Rules: never build HTML from strings, no eval, no inline handlers (the CSP allows
// only our own files and enforces Trusted Types).
'use strict';
(() => {
  // The few texts this file writes, in the page's language (<html lang>).
  const thai = {
    'Copied': 'คัดลอกแล้ว',
    'Copy failed': 'คัดลอกไม่สำเร็จ',
    'Test conversation': 'บทสนทนาทดสอบ',
    'You (as customer)': 'คุณ (ในฐานะลูกค้า)',
    'Attached:': 'แนบ:',
    'Bot is replying': 'บอตกำลังตอบ',
    'Unsaved changes': 'ยังไม่ได้บันทึก',
    'Show': 'แสดง',
    'Hide': 'ซ่อน',
    'Show password': 'แสดงรหัสผ่าน',
    'Hide password': 'ซ่อนรหัสผ่าน',
  };
  const t = (text) => (document.documentElement.lang === 'th' && thai[text]) || text;
  const status = document.createElement('p');
  status.className = 'visually-hidden';
  status.setAttribute('role', 'status');
  document.body.append(status);

  const say = (button, text) => {
    const label = button.dataset.label || button.textContent;
    button.dataset.label = label;
    button.textContent = text;
    status.textContent = text;
    setTimeout(() => { button.textContent = label; }, 1500);
  };

  // <button type="button" data-copy="ID" hidden>Copy</button> copies the
  // value of an input, or the text of any other element, with that id.
  if (navigator.clipboard) {
    for (const button of document.querySelectorAll('button[data-copy]')) {
      const target = document.getElementById(button.dataset.copy);
      if (!target) continue;
      button.hidden = false;
      button.addEventListener('click', async () => {
        const text = target instanceof HTMLInputElement ? target.value : target.textContent;
        try {
          await navigator.clipboard.writeText(text);
          say(button, t('Copied'));
        } catch {
          say(button, t('Copy failed'));
        }
      });
    }
  }

  // <button type="button" data-show-password="ID" hidden> shows and hides what
  // is typed in the password field with that id. It is hidden again when the
  // form is sent, so the browser saves it as a password, and when Back brings
  // the page up as it was left.
  for (const button of document.querySelectorAll('button[data-show-password]')) {
    const box = document.getElementById(button.dataset.showPassword);
    if (!box) continue;
    const show = (on) => {
      box.type = on ? 'text' : 'password';
      button.textContent = t(on ? 'Hide' : 'Show');
      button.setAttribute('aria-label', t(on ? 'Hide password' : 'Show password'));
    };
    show(false);
    button.hidden = false;
    button.addEventListener('click', () => show(box.type === 'password'));
    box.form?.addEventListener('submit', () => show(false));
    window.addEventListener('pageshow', () => show(false));
  }

  // <p role="status" data-picked="NAME" data-text="{n} selected" hidden> in a
  // form counts the form's ticked boxes of that name, wherever they are. The
  // form's button stands out only once there is something to send; it works
  // before that too, and the page then says what is missing.
  for (const count of document.querySelectorAll('[data-picked]')) {
    const form = count.closest('form');
    const button = form.querySelector('button[type=submit]');
    const show = () => {
      const n = [...form.elements].filter((box) => box.name === count.dataset.picked && box.checked).length;
      const text = count.dataset.text.replace('{n}', String(n));
      if (count.textContent !== text) count.textContent = text; // else it is read out again
      button.classList.toggle('primary', n > 0);
    };
    show();
    count.hidden = false;
    document.addEventListener('change', show);
    window.addEventListener('pageshow', show); // Back brings the ticks back
  }

  // The bar that stays at the bottom of the window (.bulk-bar): tell the items
  // above it how tall it is, so a focused one is scrolled clear of it. A bar
  // that would fill most of the window (large text) does not stay.
  for (const bar of document.querySelectorAll('.pick-area .bulk-bar')) {
    const fit = () => {
      bar.closest('.pick-area').style.setProperty('--bar', bar.offsetHeight + 'px');
      bar.classList.toggle('tall', bar.offsetHeight > window.innerHeight * 0.4);
    };
    new ResizeObserver(fit).observe(bar);
    window.addEventListener('resize', fit);
  }

  // <textarea data-enter-send>: Enter sends the form, Shift+Enter adds a new
  // line. Enter that finishes a word in an input method (Thai, Japanese, ...)
  // is left alone, and an empty box with no file chosen does not send.
  for (const box of document.querySelectorAll('textarea[data-enter-send]')) {
    const hintEl = box.dataset.enterSend && document.getElementById(box.dataset.enterSend);
    if (hintEl) {
      hintEl.hidden = false;
      box.setAttribute('aria-describedby', hintEl.id);
    }
    box.addEventListener('keydown', (event) => {
      if (event.key !== 'Enter' || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return;
      if (event.isComposing || event.keyCode === 229) return;
      event.preventDefault();
      const form = box.form;
      if (!form) return;
      const files = form.querySelector('input[type=file]');
      if (box.value.trim() === '' && !(files && files.files && files.files.length)) return;
      form.requestSubmit();
    });
  }

  // <form data-busy="Sending…">: while the server works on the reply, show the
  // customer's message and a typing bubble at once, and block a second send.
  // The page itself is still a plain form post.
  const el = (tag, className, text) => {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text) node.textContent = text;
    return node;
  };
  const showPending = (form) => {
    const section = form.closest('section');
    if (!section) return;
    let chat = section.querySelector('.chat');
    if (!chat) {
      chat = el('div', 'chat');
      chat.setAttribute('role', 'log');
      chat.setAttribute('aria-label', t('Test conversation'));
      const empty = section.querySelector('.empty');
      if (empty) empty.replaceWith(chat); else form.before(chat);
    }
    const box = form.querySelector('textarea');
    const text = box ? box.value.trim() : '';
    const files = form.querySelector('input[type=file]');
    const names = files && files.files ? Array.from(files.files, (f) => f.name) : [];
    const mine = el('div', 'bubble user pending');
    mine.append(el('span', 'who', t('You (as customer)')));
    if (text) mine.append(text);
    if (names.length) mine.append((text ? '\n' : '') + t('Attached:') + ' ' + names.join(', '));
    const typing = el('div', 'bubble assistant typing pending');
    typing.setAttribute('role', 'status');
    const dots = el('span', 'dots');
    dots.setAttribute('aria-hidden', 'true');
    dots.append(el('span'), el('span'), el('span'));
    typing.append(dots, el('span', '', t('Bot is replying')));
    chat.append(mine, typing);
    typing.scrollIntoView({ block: 'nearest' });
  };
  document.addEventListener('submit', (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement) || !form.dataset.busy || event.defaultPrevented) return;
    if (form.getAttribute('aria-busy') === 'true') {
      event.preventDefault();
      return;
    }
    form.setAttribute('aria-busy', 'true');
    for (const button of form.querySelectorAll('button[type=submit]')) {
      button.dataset.label = button.textContent;
      button.textContent = form.dataset.busy;
      button.disabled = true;
    }
    // Read-only, not disabled: a disabled field would not be sent.
    for (const box of form.querySelectorAll('textarea')) box.readOnly = true;
    showPending(form);
  });
  // Back/forward can restore the page as it was left: undo the busy state.
  window.addEventListener('pageshow', (event) => {
    if (!event.persisted) return;
    for (const form of document.querySelectorAll('form[data-busy][aria-busy]')) {
      form.removeAttribute('aria-busy');
      for (const box of form.querySelectorAll('textarea')) box.readOnly = false;
      for (const button of form.querySelectorAll('button[type=submit]')) {
        button.disabled = false;
        if (button.dataset.label) button.textContent = button.dataset.label;
      }
    }
    for (const node of document.querySelectorAll('.bubble.pending')) node.remove();
  });

  // <div role="alert" data-focus>: what went wrong is where the keyboard and a
  // screen reader start, not the top of the page.
  const focusOn = (box) => {
    box.tabIndex = -1;
    box.focus();
  };
  document.querySelectorAll('[data-focus]').forEach(focusOn); // a page has one at most

  // The phone menu, a Team confirmation and a floating price form: close it
  // when focus moves on, so nothing focused hides under it, and on Escape. A
  // price form drawn in its card covers nothing, and stays.
  for (const menu of document.querySelectorAll('details.menu, details[name=team-confirm], details.price-form')) {
    const covers = () => !menu.matches('.price-form') || getComputedStyle(menu.querySelector('form')).position === 'absolute';
    menu.addEventListener('focusout', (event) => {
      // relatedTarget is null for taps that do not move focus (Safari): keep it open then.
      if (menu.open && event.relatedTarget && !menu.contains(event.relatedTarget) && covers()) menu.open = false;
    });
    // Focus that lands outside it without leaving it first (a tap on the page) closes it too.
    document.addEventListener('focusin', (event) => {
      if (menu.open && !menu.contains(event.target) && covers()) menu.open = false;
    });
    menu.addEventListener('keydown', (event) => {
      if (event.key !== 'Escape' || !menu.open) return;
      menu.open = false;
      menu.querySelector('summary').focus();
    });
  }

  // Web Awesome menus and the dialog that asks first. The page is drawn with
  // the ordinary forms showing and <wa-dropdown data-row-menu hidden> beside
  // them; once the parts work, the menu takes the place of the fold-outs. A
  // plain button (Resend) stays. An item's value is the id of the form it sends. <form data-ask="Question?"> is asked about in
  // the page's one <wa-dialog data-ask-dialog>, with the form's own hint and
  // button text. The form itself is what is sent, the same as without script.
  const setUpRowMenus = (menus, dialog) => {
    const yes = dialog.querySelector('[data-ask-yes]');
    let asked = null;
    const ask = (form) => {
      asked = form;
      dialog.label = form.dataset.ask;
      const who = dialog.querySelector('.asking-who');
      who.textContent = form.dataset.askWho || '';
      who.hidden = !form.dataset.askWho;
      dialog.querySelector('.asking-text').textContent = form.querySelector('.hint').textContent;
      yes.textContent = form.querySelector('button[type=submit]').textContent;
      yes.disabled = false;
      dialog.open = true;
    };
    // Closed before it sends: a second click finds nothing to send, and after
    // "Stay" at the browser's unsaved-changes question the page is free again.
    yes.addEventListener('click', () => {
      const form = asked;
      if (!form) return;
      asked = null;
      yes.disabled = true;
      dialog.open = false;
      form.requestSubmit();
    });
    // The menu is seen above Resend on a phone's cards and after it in the
    // table, so its place in the keyboard order changes with the width.
    const cards = window.matchMedia('(max-width: 640px)');
    const placeMenus = () => {
      for (const menu of menus) {
        if (cards.matches) menu.parentElement.prepend(menu); else menu.parentElement.append(menu);
      }
    };
    placeMenus();
    cards.addEventListener('change', placeMenus);
    dialog.hidden = false;
    for (const menu of menus) {
      menu.addEventListener('wa-select', (event) => ask(document.getElementById(event.detail.item.value)));
      for (const foldOut of menu.parentElement.querySelectorAll(':scope > details')) foldOut.hidden = true;
      menu.hidden = false;
    }
  };
  const rowMenus = document.querySelectorAll('wa-dropdown[data-row-menu]');
  const askDialog = document.querySelector('wa-dialog[data-ask-dialog]');
  if (rowMenus.length && askDialog) {
    Promise.all(['wa-dropdown', 'wa-dropdown-item', 'wa-dialog', 'wa-icon'].map((name) => customElements.whenDefined(name)))
      .then(() => setUpRowMenus(rowMenus, askDialog));
  }

  // <textarea data-preview="ID" data-count="ID">: show the text as typed in
  // the preview element and its length (characters, as the server counts)
  // in the counter. Text only (textContent), never HTML.
  const livePreview = (box) => {
    const preview = document.getElementById(box.dataset.preview);
    const count = document.getElementById(box.dataset.count || '');
    box.addEventListener('input', () => {
      const text = box.value.trim();
      if (preview) preview.textContent = text;
      if (count) count.textContent = String([...text].length);
    });
  };
  document.querySelectorAll('textarea[data-preview]').forEach(livePreview);

  // <form data-confirm="Question?"> asks before it is sent.
  document.addEventListener('submit', (event) => {
    const form = event.target;
    if (form instanceof HTMLFormElement && form.dataset.confirm && !window.confirm(form.dataset.confirm)) {
      event.preventDefault();
    }
  });

  // Menu groups fold when their heading is clicked. The folded ones are kept
  // in the admin_nav cookie ("bot.settings") so the next page draws them
  // folded; the sidebar and the phone menu stay in step.
  const navGroups = document.querySelectorAll('details.nav-group[data-group]');
  const foldedNow = () => {
    const m = document.cookie.match(/(?:^|;\s*)admin_nav=([a-z.]*)/);
    return new Set(m && m[1] ? m[1].split('.') : []);
  };
  for (const group of navGroups) {
    // Only a click on the heading counts: the browser also fires "toggle"
    // while drawing the page, and the open page's group is always drawn open.
    group.querySelector('summary')?.addEventListener('click', () => { group.dataset.userToggle = '1'; });
    group.addEventListener('toggle', () => {
      if (!group.dataset.userToggle) return;
      delete group.dataset.userToggle;
      for (const twin of navGroups) {
        if (twin !== group && twin.dataset.group === group.dataset.group) twin.open = group.open;
      }
      const folded = foldedNow();
      if (group.open) folded.delete(group.dataset.group); else folded.add(group.dataset.group);
      const secure = location.protocol === 'https:' ? '; secure' : '';
      document.cookie = 'admin_nav=' + [...folded].join('.') + '; path=/admin; max-age=31536000; samesite=strict' + secure;
    });
  }

  // The menu scrolls on its own when it is taller than the window. Each
  // click loads a new page, which used to draw the menu from the top again,
  // so the item just clicked jumped out of sight (owner, 2026-11-23). Keep
  // where it was for this tab; without a saved place (a bookmark, a new tab)
  // scroll just far enough to show the open page's item.
  const navScrollKey = 'admin_nav_scroll';
  const savedPlace = () => {
    try { return sessionStorage.getItem(navScrollKey); } catch (_) { return null; /* storage blocked */ }
  };
  const scrollToShow = (sidebar, link) => {
    const item = link.getBoundingClientRect();
    const box = sidebar.getBoundingClientRect();
    if (item.bottom > box.bottom) sidebar.scrollTop += item.bottom - box.bottom + 16;
    else if (item.top < box.top) sidebar.scrollTop -= box.top - item.top + 16;
  };
  const keepMenuPlace = (sidebar) => {
    const saved = savedPlace();
    if (saved !== null) sidebar.scrollTop = Number(saved) || 0;
    const current = document.querySelector('.sidebar [aria-current="page"]');
    if (current) scrollToShow(sidebar, current);
    window.addEventListener('pagehide', () => {
      try { sessionStorage.setItem(navScrollKey, String(sidebar.scrollTop)); } catch (_) { /* storage blocked */ }
    });
  };
  document.querySelectorAll('.sidebar').forEach(keepMenuPlace);

  // The account dropdown opens the picked account at once; its Open button
  // stays only for browsers without scripts.
  for (const box of document.querySelectorAll('select[data-autosubmit]')) {
    box.form?.classList.add('auto');
    box.addEventListener('change', () => box.form?.requestSubmit());
  }

  // Unsaved changes. A form that saves (method=post, with fields a person
  // fills in) is compared with how the page drew it: while it differs, an
  // "Unsaved changes" note shows by its button and leaving the page asks
  // first (the browser's own "Leave site?" box). A form the server sent back
  // with "Not saved." (data-unsaved) counts as changed from the start.
  // <form data-no-warn> opts out (the test chat).
  const fieldText = (value) => (typeof value === 'string' ? value : value.name + ':' + value.size);
  const fieldsOf = (form) => [...new FormData(form)].map(([name, value]) => name + '=' + fieldText(value)).join('&');
  const fillable = 'input:not([type=hidden]):not([type=submit]):not([type=button]), textarea, select';
  const savingForms = [...document.querySelectorAll('form[method=post]:not([data-no-warn])')]
    .filter((form) => form.querySelector(fillable));
  const drawn = new Map(savingForms.map((form) => [form, fieldsOf(form)]));
  const formAfter = (alert) => {
    const own = alert.closest('form');
    if (own) return savingForms.includes(own) ? own : undefined;
    const area = alert.closest('section, .card') || alert.parentElement;
    return savingForms.find((form) => area.contains(form) && (alert.compareDocumentPosition(form) & Node.DOCUMENT_POSITION_FOLLOWING));
  };
  const markRejected = (alert) => {
    const form = formAfter(alert);
    if (form) drawn.set(form, null);
  };
  document.querySelectorAll('[data-unsaved]').forEach(markRejected);
  const changed = (form) => drawn.get(form) === null || fieldsOf(form) !== drawn.get(form);
  const notes = new Map();
  const noteFor = (form) => {
    if (notes.has(form)) return notes.get(form);
    const buttons = form.querySelectorAll('button[type=submit], button:not([type])');
    const last = buttons[buttons.length - 1];
    const note = last ? el('span', 'unsaved-note', t('Unsaved changes')) : null;
    if (note) last.after(note);
    notes.set(form, note);
    return note;
  };
  const showNote = (form) => {
    const note = noteFor(form);
    if (note) note.hidden = !changed(form);
  };
  savingForms.filter((form) => drawn.get(form) === null).forEach(showNote);
  const onEdit = (event) => {
    const form = event.target.form;
    if (drawn.has(form)) showNote(form);
  };
  document.addEventListener('input', onEdit);
  document.addEventListener('change', onEdit);
  let sending = null;
  document.addEventListener('submit', (event) => {
    if (!event.defaultPrevented) sending = event.target;
  });
  window.addEventListener('beforeunload', (event) => {
    const unsaved = savingForms.some((form) => form !== sending && changed(form));
    sending = null;
    if (!unsaved) return;
    event.preventDefault();
    event.returnValue = '';
  });

  // Save messages (data-flash) show once: done=/saved= leave the address so a
  // reload or a bookmark does not repeat them. When the page opens scrolled
  // to an item (a knowledge edit jumps to its row), the message is out of
  // sight, so it floats at the bottom for six seconds.
  const flash = document.querySelector('[data-flash]');
  const dropDoneFromAddress = () => {
    const address = new URL(location.href);
    if (!address.searchParams.has('done') && !address.searchParams.has('saved')) return;
    for (const key of ['done', 'saved', 'chunks', 'count', 'outcome', 'items', 'to', 'n']) address.searchParams.delete(key);
    history.replaceState(history.state, '', address);
  };
  const floatIfOutOfSight = () => {
    const box = flash.getBoundingClientRect();
    if (box.bottom > 0 && box.top < window.innerHeight) return;
    flash.classList.add('toast');
    setTimeout(() => flash.classList.remove('toast'), 6000);
  };
  const showSavedOnce = () => {
    if (!flash) return;
    dropDoneFromAddress();
    window.addEventListener('load', floatIfOutOfSight);
  };
  showSavedOnce();

  // <main data-changed="ADDRESS"> (the Inbox) keeps itself fresh. It asks that
  // address whether anything is new, and only then fetches the page again and
  // changes what differs, so the place in the list, the keyboard's place and a
  // half-typed search stay. It asks nothing while the tab is hidden, less often
  // while the server fails, and stops when nobody has touched the page for two
  // hours. What it asks is marked (X-Pronto-Refresh): nobody is there, so it does
  // not count as use of the sign-in and searches nothing again. The part with
  // data-held stays as it is on the open page.
  const keyOf = (node) => (node && node.dataset ? node.dataset.key : undefined);
  const dropOldAttributes = (now, next) => {
    for (const { name } of [...now.attributes]) if (!next.hasAttribute(name)) now.removeAttribute(name);
  };
  const matchAttributes = (now, next) => {
    dropOldAttributes(now, next);
    for (const { name, value } of next.attributes) if (now.getAttribute(name) !== value) now.setAttribute(name, value);
  };
  const staysAsItIs = (now, next) => now.isEqualNode(next) || next instanceof Element && next.hasAttribute('data-held');
  const match = (now, next) => {
    if (staysAsItIs(now, next)) return;
    if (now.nodeName !== next.nodeName) {
      now.replaceWith(document.importNode(next, true));
    } else if (now instanceof Element) {
      matchAttributes(now, next);
      matchChildren(now, next);
    } else {
      now.nodeValue = next.nodeValue;
    }
  };
  // Children with a data-key are the same row or message wherever they are now.
  // rowsThatStay removes those that are gone and returns the others by key.
  const rowsThatStay = (now, next) => {
    const wanted = new Set([...next.children].map(keyOf));
    const rows = new Map();
    for (const child of [...now.children]) {
      const key = keyOf(child);
      if (key === undefined) continue;
      if (wanted.has(key)) rows.set(key, child); else child.remove();
    }
    return rows;
  };
  // What child is on the open page: its row, or whatever without a key is at.
  const counterpart = (child, at, rows) => {
    const key = keyOf(child);
    if (key !== undefined) return rows.get(key);
    return keyOf(at) === undefined ? at : null;
  };
  // Puts child before at, and returns where the next one goes.
  const place = (now, child, at, rows) => {
    const same = counterpart(child, at, rows);
    if (!same) {
      now.insertBefore(document.importNode(child, true), at);
      return at;
    }
    const after = same === at ? at.nextSibling : at;
    if (same !== at) now.insertBefore(same, at);
    match(same, child);
    return after;
  };
  const removeFrom = (at) => {
    while (at) {
      const rest = at.nextSibling;
      at.remove();
      at = rest;
    }
  };
  const matchChildren = (now, next) => {
    const rows = rowsThatStay(now, next);
    let at = now.firstChild;
    for (const child of [...next.childNodes]) at = place(now, child, at, rows);
    removeFrom(at);
  };
  const fetchPage = () => new Promise((resolve, reject) => {
    const ask = new XMLHttpRequest(); // gives a document without making HTML from text here
    ask.responseType = 'document';
    ask.timeout = 20000;
    ask.onload = () => (ask.status < 500 && ask.response ? resolve(ask.response) : reject(new Error('no page')));
    ask.onerror = ask.ontimeout = reject;
    ask.open('GET', location.href);
    ask.setRequestHeader('X-Pronto-Refresh', '1');
    ask.send();
  });
  const keepFresh = (main) => {
    const every = 5000, slowest = 60000, forgotten = 2 * 60 * 60 * 1000;
    let wait = every, failed = 0, timer = 0, busy = false, touched = Date.now(), drawnAt = Date.now();
    const sayOff = (off) => { for (const note of main.querySelectorAll('[data-live-off]')) note.hidden = !off; };
    const draw = async () => {
      const page = await fetchPage();
      const next = page.querySelector('main[data-changed]');
      if (!next) { // signed out, or no longer allowed: let the browser show what is there
        location.reload();
        return;
      }
      match(main, next);
      document.title = page.title;
      const links = (doc) => [...doc.querySelectorAll('a[href^="/admin/inbox?"]')].filter((a) => a.querySelector('.nav-label'));
      const nextLinks = links(page);
      links(document).forEach((link, i) => { if (nextLinks[i]) match(link, nextLinks[i]); });
      drawnAt = Date.now();
    };
    // Once a minute anyway, for "2 min" to become "3 min".
    const isOld = async (answer) => (await answer.json()).changed || Date.now() - drawnAt > 60000;
    const check = async () => {
      const answer = await fetch(main.dataset.changed, { redirect: 'manual', cache: 'no-store', signal: AbortSignal.timeout(20000) });
      if (answer.type === 'opaqueredirect') {
        location.reload();
        return;
      }
      if (!answer.ok) throw new Error('not now');
      if (await isOld(answer)) await draw();
    };
    const resting = () => document.hidden || Date.now() - touched > forgotten;
    const plan = (ms) => {
      clearTimeout(timer);
      timer = setTimeout(turn, ms);
    };
    const turn = async () => {
      if (busy || resting()) return;
      busy = true;
      try {
        await check();
        failed = 0;
        wait = every;
      } catch {
        failed += 1;
        wait = Math.min(wait * 2, slowest);
      }
      busy = false;
      sayOff(failed > 1);
      plan(wait);
    };
    const touch = () => {
      const slept = Date.now() - touched > forgotten;
      touched = Date.now();
      if (slept) plan(0);
    };
    for (const kind of ['pointerdown', 'keydown', 'wheel']) document.addEventListener(kind, touch, { passive: true });
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) return;
      touched = Date.now();
      plan(0);
    });
    window.addEventListener('pageshow', (event) => { if (event.persisted) plan(0); });
    plan(every);
  };
  document.querySelectorAll('main[data-changed]').forEach(keepFresh);
})();
