
'use strict';
// compose writes the decisions file of the choices c on the screens ids, in this round. It writes what Decisions of
// package uireview writes; the page downloads it, and the exported page has no server to write it.
function compose(ids, round, c) {
  const by = new Map(c.screens.map(s => [s.id, s]));
  const overall = (c.reason || '').trim();
  const said = [], kept = [], screens = [];
  for (const id of ids) {
    const s = by.get(id);
    const reason = (s.reason || '').trim();
    if (s.verdict === 'change') {
      said.push('Screen ' + id + ', change it: ' + reason);
    } else if (reason) {
      said.push('Screen ' + id + ', approved: ' + reason);
      screens.push({id: 'ui-r' + round + '-screen-' + id, text: 'Screen ' + id + ', approved: ' + reason});
    } else {
      kept.push(id);
    }
  }
  if (c.verdict === 'approve') {
    let text = "Approved the UI design's screens as prototyped: " + ids.join(', ') + '.';
    if (overall) text += '\n' + overall;
    return {decisions: [{id: 'ui-r' + round + '-screens', text: text}, ...screens]};
  }
  const parts = ['The product owner sends the UI design back.', ...said];
  if (overall) parts.push(overall);
  if (kept.length) parts.push('Approved as they are: ' + kept.join(', ') + '.');
  return {reason: parts.join('\n\n')};
}

// problem is why the choices c make no decisions file yet, or ''.
function problem(ids, round, c) {
  const by = new Map(c.screens.map(s => [s.id, s]));
  for (const id of ids) {
    const s = by.get(id);
    if (!s || !s.verdict) return 'Decide the screen ' + id + '.';
    if (s.verdict === 'change' && !(s.reason || '').trim()) return 'Say what to change on the screen ' + id + '.';
  }
  if (!c.verdict) return 'Say whether you approve the design or send it back.';
  const changes = c.screens.some(s => s.verdict === 'change');
  if (c.verdict === 'approve' && changes) return 'A design with a screen to change is sent back, not approved.';
  if (c.verdict === 'change' && !changes && !(c.reason || '').trim()) return 'Say why the design goes back, or what to change on a screen.';
  // ygg run approve reads a decisions file of 64 KiB at most.
  if (new TextEncoder().encode(JSON.stringify(compose(ids, round, c), null, 2) + '\n').length > 65536) return 'The reasons make a decisions file over 64 KiB: shorten them.';
  return '';
}

function start() {
  const page = document.body;
  const ids = page.dataset.screens.split(' ');
  const offline = page.dataset.offline === 'true';
  const round = Number(page.dataset.round);
  const kept = 'ygg-ui-' + page.dataset.run + '-' + round;
  const cards = [...document.querySelectorAll('.card')];
  const result = document.getElementById('result');
  const field = name => document.querySelector('[name="' + name + '"]');
  const chosen = name => (document.querySelector('[name="' + name + '"]:checked') || {}).value || '';
  const read = () => ({
    verdict: chosen('overall'),
    reason: field('overall-reason').value,
    screens: ids.map(id => ({id: id, verdict: chosen('screen-' + id), reason: field('reason-' + id).value})),
  });
  let mode = 'light', width = 390, height = 844, at = 0;

  function fit() {
    for (const frame of document.querySelectorAll('iframe')) {
      const stage = frame.parentElement;
      if (!stage.clientWidth) continue;
      const scale = Math.min(1, stage.clientWidth / (width + 2));
      frame.style.width = width + 'px';
      frame.style.height = height + 'px';
      frame.style.transform = 'scale(' + scale + ')';
      stage.style.height = Math.ceil((height + 2) * scale) + 'px';
    }
  }
  function paint() {
    for (const frame of document.querySelectorAll('iframe')) {
      if (offline) {
        const other = mode === 'light' ? 'dark' : 'light';
        const next = frame.srcdoc.replace('<html lang="en" data-theme="' + other + '">', '<html lang="en" data-theme="' + mode + '">');
        if (next !== frame.srcdoc) frame.srcdoc = next;
      } else if (frame.getAttribute('src') !== frame.dataset[mode]) {
        frame.setAttribute('src', frame.dataset[mode]);
      }
    }
  }
  function show(n) {
    at = Math.max(0, Math.min(cards.length - 1, n));
    cards.forEach((card, i) => { card.hidden = i !== at; });
    document.getElementById('views').hidden = at === cards.length - 1;
    document.getElementById('back').disabled = at === 0;
    document.getElementById('next').disabled = at === cards.length - 1;
    mark();
    fit();
  }
  function mark() {
    const words = {approve: 'Approved', change: 'Change asked', '': 'Not decided'};
    const progress = document.getElementById('progress');
    const decided = document.getElementById('decided');
    progress.textContent = '';
    decided.textContent = '';
    cards.forEach((card, i) => {
      const id = card.dataset.screen;
      const verdict = id ? chosen('screen-' + id) : chosen('overall');
      card.dataset.verdict = verdict;
      const step = document.createElement('li');
      step.textContent = id ? (i + 1) + '. ' + id : 'Summary';
      step.dataset.verdict = verdict;
      if (i === at) step.setAttribute('aria-current', 'step');
      step.addEventListener('click', () => show(i));
      progress.append(step);
      if (!id) return;
      card.querySelector('.badge').textContent = verdict ? words[verdict] : '';
      const line = document.createElement('li');
      line.textContent = id + ': ' + words[verdict] + (field('reason-' + id).value.trim() ? '. ' + field('reason-' + id).value.trim() : '');
      decided.append(line);
    });
  }
  function offer(decisions) {
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([JSON.stringify(decisions, null, 2) + '\n'], {type: 'application/json'}));
    link.download = page.dataset.run + '-ui-' + round + '.decisions.json';
    link.click();
    return link.download;
  }
  async function save() {
    const c = read();
    const why = problem(ids, round, c);
    if (why) { result.textContent = why; return null; }
    if (offline) {
      const decisions = compose(ids, round, c);
      if (Object.values(decisions).flat().some(x => [...(x.text || x)].length > 4096)) {
        result.textContent = 'The reasons are too long: shorten them.';
        return null;
      }
      try { localStorage.setItem(kept, JSON.stringify(c)); } catch (e) { /* the download holds them */ }
      return {decisions: decisions, command: decisions.reason ? page.dataset.reject : page.dataset.approve};
    }
    const key = location.pathname.split('/')[2];
    try {
      const response = await fetch(location.pathname + 'save', {
        method: 'POST', headers: {'Content-Type': 'application/json', 'X-Ygg-Token': key}, body: JSON.stringify(c),
      });
      const answer = await response.json();
      if (!response.ok) { result.textContent = answer.error; return null; }
      result.textContent = 'Saved in ' + answer.path + '. The operator now runs: ' + answer.command;
      return answer;
    } catch (e) {
      result.textContent = 'The server did not answer: is ygg run review still running? ' + e.message;
      return null;
    }
  }

  document.getElementById('back').addEventListener('click', () => show(at - 1));
  document.getElementById('next').addEventListener('click', () => show(at + 1));
  for (const button of document.querySelectorAll('#views button')) {
    button.addEventListener('click', () => {
      const group = button.dataset.mode ? '[data-mode]' : '[data-width]';
      for (const other of document.querySelectorAll('#views ' + group)) other.setAttribute('aria-pressed', String(other === button));
      if (button.dataset.mode) {
        mode = button.dataset.mode;
        paint();
      } else {
        width = Number(button.dataset.width);
        height = Number(button.dataset.height);
        fit();
      }
    });
  }
  const saveButton = document.getElementById('save');
  if (saveButton) saveButton.addEventListener('click', save);
  document.getElementById('download').addEventListener('click', async () => {
    const saved = await save();
    if (!saved) return;
    const name = offer(saved.decisions);
    if (offline) result.textContent = 'Downloaded ' + name + '. Give it to the operator, who runs: ' + saved.command + ' with --decisions ' + name;
  });
  document.addEventListener('change', mark);
  addEventListener('resize', fit);
  if (offline) {
    // The exported page has no server to reopen from: it reopens on what this browser kept.
    try {
      const c = JSON.parse(localStorage.getItem(kept));
      for (const s of c.screens) {
        if (s.verdict) document.querySelector('[name="screen-' + s.id + '"][value="' + s.verdict + '"]').checked = true;
        field('reason-' + s.id).value = s.reason || '';
      }
      if (c.verdict) document.querySelector('[name="overall"][value="' + c.verdict + '"]').checked = true;
      field('overall-reason').value = c.reason || '';
    } catch (e) { /* nothing kept yet */ }
    paint();
  }
  show(chosen('overall') ? cards.length - 1 : 0);
}

if (typeof document !== 'undefined') start();
