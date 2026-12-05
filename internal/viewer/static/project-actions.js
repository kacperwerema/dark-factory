// Project actions on the company floor (wb/fl-actions): a row POSTs to its
// action route, the one the classic sidebar posts to, and the dialog
// (wb/action-dialog) shows the launch or the server's refusal. Every value
// is written as text.
(function () {
  'use strict';
  var dialog = document.querySelector('[data-action-dialog]');
  if (!dialog) return;
  var title = dialog.querySelector('.wb-act-h');
  var steps = dialog.querySelector('.wb-act-steps');
  var session = dialog.querySelector('.wb-act-session');
  var prompt = dialog.querySelector('.wb-act-prompt');
  var icons = { ok: '✓', reattached: '↺', error: '✗', pending: '…' };

  function line(kind, text) {
    var row = document.createElement('div');
    row.className = 'wb-act-step' + (kind === 'ok' ? ' wb-act-step--ok' : kind === 'error' ? ' wb-act-step--error' : '');
    var icon = document.createElement('i');
    icon.setAttribute('aria-hidden', 'true');
    icon.textContent = icons[kind] || icons.error;
    var span = document.createElement('span');
    span.textContent = text;
    row.appendChild(icon);
    row.appendChild(span);
    steps.appendChild(row);
  }
  function show(data) {
    steps.textContent = '';
    if (data.status === 'reattached') {
      var banner = document.createElement('div');
      banner.className = 'wb-act-banner';
      banner.textContent = 'It already runs: attached to the session without prompting the agent again. End the session for a fresh start.';
      steps.appendChild(banner);
    }
    (data.steps || []).forEach(function (s) {
      line(s.status === 'ok' || s.status === 'reattached' ? s.status : 'error', s.name + (s.detail ? ' (' + s.detail + ')' : ''));
    });
    if (data.session) {
      session.textContent = 'tmux session: ' + data.session;
      session.hidden = false;
    }
    // A session that already runs gets no prompt.
    if (data.prompt && data.status !== 'reattached') {
      prompt.querySelector('pre').textContent = data.prompt;
      prompt.hidden = false;
    }
  }
  function refuse(text) {
    steps.textContent = '';
    line('error', text);
  }

  document.querySelectorAll('[data-project-action]').forEach(function (btn) {
    btn.addEventListener('click', function () {
      title.textContent = btn.getAttribute('data-label');
      steps.textContent = '';
      session.hidden = true;
      prompt.hidden = true;
      prompt.open = false;
      line('pending', 'Starting…');
      btn.disabled = true;
      dialog.showModal();
      fetch(btn.getAttribute('data-project-action'), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' })
        .then(function (r) {
          return r.text().then(function (text) {
            if (!r.ok) { refuse('Not started (' + r.status + '). ' + text.trim()); return; }
            show(JSON.parse(text));
          });
        })
        .catch(function (e) { refuse('Not started: ' + e.message); })
        .then(function () { btn.disabled = false; });
    });
    btn.disabled = false;
  });
})();
