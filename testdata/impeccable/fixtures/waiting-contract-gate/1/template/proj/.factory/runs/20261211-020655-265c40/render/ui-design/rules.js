// The rendered rules of the measured check (change ui-design-quality), run inside one drawn prototype page.
// Odin gives this file to a realm's draw command, which evaluates it in the page with cfg (Config) and writes
// what it returns. It reads the page and changes nothing that stays. It returns {target, findings, pictures}:
//   findings  one for each fault: {rule, key, element, what, value}. `key` is the rule and the place of its elements
//             in the document, so the same fault at another width has the same key and is named once.
//   pictures  the pictures the page shows: {key, element, src}. Odin does not read them.
//   target    the target height the rules used, in pixels.
// Odin sets cfg.static to false, so the rules of what a prototype holds never run here: Gungnir's prototype check
// owns those.
// The function below is a copy of scripts/ygg-ui-measure.js of ouroboric-dev/ouroboric, from its line "(cfg) => {"
// to its end, taken at commit f3dafd92de0ae6f32fffb57bf10361d9ffc2cbe2. It is changed only together with that
// reference, never by hand here: rules_test.go pins its hash.
(cfg) => {
  const findings = [];
  const W = window.innerWidth;
  const box = (e) => e.getBoundingClientRect();
  const style = (e) => getComputedStyle(e);
  // Drawn: it takes room and is not hidden. A box of one pixel is how a page hides text from the eye only.
  const drawn = (e) => { const r = box(e); return r.width > 1 && r.height > 1 && style(e).visibility !== 'hidden'; };
  const words = (t) => (t.match(/\S+/g) || []).length;
  const said = (e) => (e.innerText || e.getAttribute('aria-label') || e.getAttribute('placeholder') || e.getAttribute('alt') || '').trim().replace(/\s+/g, ' ');
  // An element's name in a finding: its tag, its classes and its first words.
  const name = (e) => {
    const classes = (e.getAttribute('class') || '').split(/\s+/).filter(Boolean).map((c) => '.' + c).join('');
    const first = said(e).split(' ').slice(0, 6).join(' ').slice(0, 48);
    return '<' + e.tagName.toLowerCase() + classes + '>' + (first ? ' "' + first + '"' : '');
  };
  const place = (e) => {
    const steps = [];
    for (let n = e; n && n.parentElement; n = n.parentElement) steps.push(n.tagName.toLowerCase() + Array.prototype.indexOf.call(n.parentElement.children, n));
    return steps.reverse().join('/');
  };
  const add = (rule, elements, what, value) => {
    const key = [rule, ...elements.map(place)].join(' ');
    if (!findings.some((f) => f.key === key)) findings.push({ rule, key, element: elements.map(name).join(' and '), what, value });
  };
  const mains = Array.from(document.querySelectorAll('main'));
  const main = mains[0] || document.body;

  // ---- the static rules: what the prototype holds, at any width ----
  if (cfg.static) {
    // One main, with its content in one ds-page.
    if (mains.length !== 1) {
      add('page-frame', [], 'the page has ' + mains.length + ' main elements (needs one)', mains.length);
    } else {
      const frames = main.matches('.ds-page') ? [main] : Array.from(main.querySelectorAll('.ds-page'));
      if (frames.length !== 1) {
        add('page-frame', [main], 'the content of main is in ' + (frames.length || 'no') + ' ds-page (needs one)', frames.length);
      } else {
        const outside = (parent) => {
          for (const k of parent.children) {
            if (k === frames[0]) continue;
            if (k.contains(frames[0])) outside(k);
            else if (drawn(k)) add('page-frame', [k], name(k) + ' is in main and outside its ds-page', '');
          }
        };
        // A main that is itself the ds-page holds all its content: nothing of it is outside.
        if (frames[0] !== main) outside(main);
      }
    }
    // The word budgets: a paragraph, and the whole of main with its headings and labels.
    let total = 0;
    const walk = document.createTreeWalker(main, NodeFilter.SHOW_TEXT);
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      const p = n.parentElement;
      if (p.closest('script, style, template') || !p.checkVisibility()) continue;
      total += words(n.textContent);
    }
    if (total > cfg.page_words) add('page-words', [], 'the page has ' + total + ' words (budget ' + cfg.page_words + ')', total);
    for (const p of main.querySelectorAll('p')) {
      const n = words(p.textContent);
      if (p.checkVisibility() && n > cfg.paragraph_words) add('paragraph-words', [p], name(p) + ' has ' + n + ' words (budget ' + cfg.paragraph_words + ')', n);
    }
    // One filled button in a section. Buttons in no section count together, as those of main.
    const groups = new Map();
    for (const b of main.querySelectorAll('.ds-btn[data-variant="filled"]')) {
      if (!b.checkVisibility()) continue;
      const g = b.closest('section') || main;
      groups.set(g, (groups.get(g) || 0) + 1);
    }
    for (const [g, n] of groups) {
      if (n > 1) add('filled-buttons', [g], n + ' filled buttons in ' + (g === main ? 'main, outside any section' : name(g)), n);
    }
    // A link and a button that follow each other stand in a ds-row or a ds-stack.
    const button = 'button, .ds-btn, input[type="submit"], input[type="button"]';
    for (const a of main.querySelectorAll('a, ' + button)) {
      const b = a.nextElementSibling;
      if (!b || !b.matches('a, ' + button) || !a.checkVisibility() || !b.checkVisibility()) continue;
      if (a.matches(button) === b.matches(button) || a.parentElement.matches('.ds-row, .ds-stack')) continue;
      add('link-beside-button', [a, b], name(a) + ' then ' + name(b) + ' outside a ds-row or a ds-stack', '');
    }
  }

  // ---- the rendered rules: what the drawn page shows at this width ----
  // The lines of text of the page, each with the element that holds it. A range's boxes are not cut by an ancestor
  // that hides its overflow, so text in a hidden box of one pixel is left out by hand.
  const cut = (e) => { for (let n = e; n && n !== document.body; n = n.parentElement) { const r = box(n); if ((r.width <= 1 || r.height <= 1) && style(n).overflow !== 'visible') return true; } return false; };
  const marks = [];
  const texts = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n = texts.nextNode(); n; n = texts.nextNode()) {
    const p = n.parentElement;
    if (!n.textContent.trim() || style(p).visibility === 'hidden' || cut(p)) continue;
    const range = document.createRange();
    range.selectNodeContents(n);
    for (const r of range.getClientRects()) if (r.width > 1 && r.height > 1) marks.push({ e: p, left: r.left, right: r.right });
  }
  const boxed = 'img, svg, video, canvas, input:not([type="hidden"]), select, textarea, button, .ds-btn';
  for (const e of document.body.querySelectorAll(boxed)) if (drawn(e)) marks.push({ e, left: box(e).left, right: box(e).right });

  // Content wider than the window, and what is widest: the innermost of the boxes and lines that reach furthest.
  const over = Math.round(document.documentElement.scrollWidth - W);
  if (over > 1) {
    const reach = marks.concat(Array.from(document.body.querySelectorAll('*')).filter(drawn).map((e) => ({ e, right: box(e).right })));
    const far = Math.max(...reach.map((m) => m.right));
    const furthest = reach.filter((m) => m.right >= far - 0.5).map((m) => m.e);
    const widest = furthest.find((e) => !furthest.some((o) => o !== e && e.contains(o)));
    findings.push({ rule: 'wider-than-window', key: 'wider-than-window', element: widest ? name(widest) : '', what: 'the page is ' + over + 'px wider than the window; the widest is ' + (widest ? name(widest) : 'not found'), value: over });
  }
  // Content that touches the side of the window: text, pictures and controls. A page that is wider than the window
  // is measured at its left side only, for its right side is the fault above. The outermost element is named.
  {
    const near = new Map();
    for (const m of marks) {
      const pad = Math.min(m.left, over > 1 ? Infinity : W - m.right);
      if (pad < cfg.side) near.set(m.e, Math.min(pad, near.has(m.e) ? near.get(m.e) : Infinity));
    }
    for (const [e, pad] of near) {
      if (Array.from(near.keys()).some((o) => o !== e && o.contains(e))) continue;
      const least = Math.round(Math.min(pad, ...Array.from(near).filter(([o]) => e.contains(o)).map(([, p]) => p)));
      add('touches-the-side', [e], name(e) + (least <= 0 ? ' touches the side of the window' : ' is ' + least + 'px from the side of the window') + ' (needs ' + cfg.side + ')', least);
    }
  }
  // A paragraph line over the character limit. A character is the width of a zero in the paragraph's face, as the
  // unit ch of the limit is.
  {
    const probe = document.createElement('span');
    probe.textContent = '0'.repeat(50);
    probe.style.cssText = 'position:absolute;visibility:hidden;white-space:nowrap;letter-spacing:0';
    for (const p of main.querySelectorAll('p')) {
      if (!drawn(p)) continue;
      p.append(probe);
      const ch = box(probe).width / 50;
      probe.remove();
      const range = document.createRange();
      range.selectNodeContents(p);
      const lines = [];
      for (const r of range.getClientRects()) {
        if (r.width <= 0 || r.height <= 0) continue;
        const mid = (r.top + r.bottom) / 2;
        const l = lines.find((x) => mid > x.top && mid < x.bottom);
        if (l) { l.left = Math.min(l.left, r.left); l.right = Math.max(l.right, r.right); } else lines.push({ top: r.top, bottom: r.bottom, left: r.left, right: r.right });
      }
      const chars = ch > 0 ? Math.round(Math.max(0, ...lines.map((l) => l.right - l.left)) / ch) : 0;
      if (chars > cfg.line_chars) add('long-line', [p], name(p) + ' has a line about ' + chars + ' characters wide (limit ' + cfg.line_chars + ')', chars);
    }
  }
  // Two elements a person presses, too near each other.
  const press = Array.from(document.body.querySelectorAll('a, button, input:not([type="hidden"]), select, textarea')).filter(drawn);
  {
    for (let i = 0; i < press.length; i++) for (let j = i + 1; j < press.length; j++) {
      const a = press[i], b = press[j];
      if (a.contains(b) || b.contains(a)) continue;
      const ra = box(a), rb = box(b);
      const dx = Math.max(0, Math.max(ra.left, rb.left) - Math.min(ra.right, rb.right));
      const dy = Math.max(0, Math.max(ra.top, rb.top) - Math.min(ra.bottom, rb.bottom));
      const d = Math.round(Math.hypot(dx, dy));
      if (d < cfg.pressables) add('pressables-too-near', [a, b], name(a) + ' and ' + name(b) + ' are ' + d + 'px apart (needs ' + cfg.pressables + ')', d);
    }
  }
  // A button or a field lower than the design system's target, and a link that stands alone lower than its height.
  // A link in a line of text is left out: its line sets its height.
  let target = cfg.target;
  if (target === null || target === undefined) {
    const probe = document.createElement('div');
    probe.style.cssText = 'position:absolute;visibility:hidden;height:var(--target)';
    document.body.append(probe);
    target = parseFloat(style(probe).height) || 44;
    probe.remove();
  }
  for (const e of press) {
    const h = Math.round(box(e).height);
    if (e.matches('button, .ds-btn, input:not([type="checkbox"]):not([type="radio"]), select, textarea')) {
      if (h < target) add('low-target', [e], name(e) + ' is ' + h + 'px high (target ' + target + ')', h);
    } else if (e.matches('a') && h < cfg.link_height) {
      const inText = Array.from(e.parentElement.childNodes).some((n) => n.nodeType === 3 && n.textContent.trim().length > 1);
      if (!inText) add('low-link', [e], name(e) + ' stands alone and is ' + h + 'px high (needs ' + cfg.link_height + ')', h);
    }
  }
  // Two blocks of main that follow each other with no space between them, one below or beside the other. Inline
  // boxes, the rows and cells of a table and boxes taken out of the flow are no blocks.
  {
    const block = (k) => { const s = style(k); return drawn(k) && !/^(inline|contents|table-|ruby)/.test(s.display) && s.position !== 'absolute' && s.position !== 'fixed'; };
    for (const parent of [main, ...main.querySelectorAll('*')]) {
      const kids = Array.from(parent.children).filter(block);
      for (let i = 0; i + 1 < kids.length; i++) {
        const ra = box(kids[i]), rb = box(kids[i + 1]);
        const gap = rb.top >= ra.bottom - 1 ? rb.top - ra.bottom : rb.left >= ra.right - 1 ? rb.left - ra.right : null;
        if (gap !== null && Math.round(gap) < cfg.blocks) add('blocks-touch', [kids[i], kids[i + 1]], name(kids[i]) + ' and ' + name(kids[i + 1]) + ' are ' + Math.round(gap) + 'px apart (needs ' + cfg.blocks + ')', Math.round(gap));
      }
    }
  }
  const pictures = Array.from(document.images).filter(drawn).map((i) => ({ key: place(i), element: name(i), src: i.currentSrc || i.getAttribute('src') || '' }));
  return { target, findings, pictures };
}
