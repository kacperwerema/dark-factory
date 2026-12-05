// The station's body (G76): a comment button on every block, its thread under
// it, and the data table's controls. They read and post …/comments, …/comments/toggle, …/comments/delete
// and …/data/<id>/status, /tier, /comment, DELETE …/data/<id>.
(function () {
  var panel = document.querySelector('[data-st-body]');
  if (!panel) return;
  var msg = panel.querySelector('[data-st-body-msg]');
  function say(text) { msg.textContent = text; }
  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function send(url, body, method) {
    return fetch(url, { method: method || 'POST', headers: { 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
      .then(function (r) {
        return r.text().then(function (t) {
          var j = {};
          try { j = JSON.parse(t); } catch (e) { j = { error: t.trim() }; }
          if (!r.ok) throw new Error(j.error || 'status ' + r.status);
          return j;
        });
      });
  }
  // A second press does it: nothing is lost to one wrong tap.
  function twice(btn, sure, go) {
    var old = btn.textContent, armed = false, timer;
    btn.addEventListener('click', function () {
      if (armed) { clearTimeout(timer); go(); return; }
      armed = true;
      btn.textContent = sure;
      timer = setTimeout(function () { armed = false; btn.textContent = old; }, 4000);
    });
  }

  // ---- comments ----
  var url = panel.getAttribute('data-comments-url');
  var comments = [];
  var ids = window.wbBlockIds;
  var itemTpl = panel.querySelector('template[data-bc-item]');
  var blocks = {}; // number → { btn, thread, section }

  function addBlock(n, wrap, section) {
    var btn = el('button', 'wb-bc-btn');
    btn.type = 'button';
    btn.setAttribute('aria-pressed', 'false');
    ids.open(btn, n);
    var thread = el('div', 'wb-bc-thread');
    thread.hidden = true;
    thread.setAttribute('data-hold-open', '');
    ids.thread(thread, n);
    wrap.append(btn, thread);
    blocks[n] = { btn: btn, thread: thread, section: section };
    btn.addEventListener('click', function () {
      thread.hidden = !thread.hidden;
      btn.setAttribute('aria-pressed', String(!thread.hidden));
      if (!thread.hidden) { draw(n); thread.querySelector('textarea').focus(); }
    });
  }

  panel.querySelectorAll('.wb-st-md[data-block-start]').forEach(function (md) {
    var n = parseInt(md.getAttribute('data-block-start'), 10);
    var section = md.closest('details.wb-st-sec');
    var kids = Array.prototype.slice.call(md.children);
    if (n > 0) {
      var head = el('div', 'wb-bc wb-bc--head');
      head.append(el('span', 'wb-note', 'On the section'));
      md.insertBefore(head, md.firstChild);
      addBlock(n - 1, head, section);
    }
    kids.forEach(function (kid, i) {
      var wrap = el('div', 'wb-bc');
      ids.block(wrap, n + i);
      md.insertBefore(wrap, kid);
      wrap.append(kid);
      addBlock(n + i, wrap, section);
    });
  });

  // The comments on block n. One whose block the body no longer has (an edit
  // shortened it) is on the last block, so every comment has a place.
  var last = Math.max.apply(null, Object.keys(blocks).map(Number));
  function place(c) { return blocks[c.block] ? c.block : last; }
  function on(n) { return comments.filter(function (c) { return place(c) === Number(n); }); }

  function counts() {
    Object.keys(blocks).forEach(function (n) {
      var mine = on(n);
      var open = mine.filter(function (c) { return c.status !== 'done'; }).length;
      var b = blocks[n].btn;
      b.className = 'wb-bc-btn' + (open ? ' wb-bc-btn--on' : '');
      b.textContent = mine.length ? (open ? '💬 ' : '✓ ') + mine.length : '💬';
      b.setAttribute('aria-label', mine.length ? mine.length + (mine.length === 1 ? ' comment' : ' comments') + ' on this block' : 'Comment on this block');
    });
    panel.querySelectorAll('details.wb-st-sec').forEach(function (d) {
      var open = comments.filter(function (c) { return c.status !== 'done' && blocks[place(c)] && blocks[place(c)].section === d; }).length;
      var chip = d.querySelector('[data-bc-count]');
      if (!chip) {
        chip = el('span', 'wb-chip wb-chip--idle');
        chip.setAttribute('data-bc-count', '');
        d.querySelector('summary').append(chip);
      }
      chip.hidden = !open;
      chip.textContent = open + (open === 1 ? ' comment' : ' comments');
    });
  }
  function load() {
    return send(url, null, 'GET').then(function (list) { comments = list || []; counts(); });
  }
  function change(n, path, body, done) {
    send(url + path, body).then(load).then(function () { draw(n); say(done); }).catch(function (e) { say('Not saved: ' + e.message); });
  }

  function draw(n) {
    var thread = blocks[n].thread, kept = thread.querySelector('textarea');
    var draft = kept ? kept.value : '';
    thread.textContent = '';
    on(n).forEach(function (c) {
      var done = c.status === 'done';
      var item = itemTpl.content.firstElementChild.cloneNode(true);
      item.classList.toggle('wb-bc-item--done', done);
      item.querySelector('[data-bc-who]').textContent = c.author || (c.source === 'app' ? 'you' : 'agent');
      item.querySelector('[data-bc-date]').textContent = (c.date || '').slice(0, 10) + (place(c) === c.block ? '' : ' · was on block ' + c.block + ', which the body no longer has');
      item.querySelector('[data-bc-text]').textContent = c.text;
      var toggle = item.querySelector('[data-bc-toggle]');
      toggle.textContent = done ? 'Reopen' : 'Done';
      toggle.addEventListener('click', function () { change(n, '/toggle', { id: c.id }, done ? 'Reopened.' : 'Marked done.'); });
      twice(item.querySelector('[data-bc-delete]'), 'Delete it?', function () { change(n, '/delete', { id: c.id }, 'Comment deleted.'); });
      thread.append(item);
    });
    var box = el('textarea', 'wb-words');
    box.rows = 2;
    box.placeholder = 'Add a comment on this block';
    box.setAttribute('aria-label', 'Comment on block ' + n);
    ids.input(box, n);
    box.value = draft;
    var add = el('button', 'wb-btn wb-btn--paper wb-btn--sm', 'Comment');
    add.type = 'button';
    ids.send(add, n);
    add.addEventListener('click', function () {
      var text = box.value.trim();
      if (!text) { say('Write the comment first.'); return; }
      add.disabled = true;
      send(url, { block: Number(n), text: text }).then(function () { box.value = ''; return load(); })
        .then(function () { draw(n); say('Comment added.'); })
        .catch(function (e) { add.disabled = false; say('Not saved: ' + e.message); });
    });
    var acts = el('div', 'wb-step-actions');
    acts.append(add);
    thread.append(box, acts);
  }
  counts();
  load().catch(function (e) { say('Could not read the comments: ' + e.message); });

  // ---- the data table ----
  panel.querySelectorAll('[data-bd]').forEach(function (table) {
    var base = table.getAttribute('data-bd');
    var rows = Array.prototype.slice.call(table.querySelectorAll('[data-bd-row]'));
    var keys = { status: 'dataTable.statusFilter', tier: 'dataTable.tierFilter' };
    var filters = Array.prototype.slice.call(table.querySelectorAll('[data-bd-filter]'));
    function value(row, kind) {
      var s = row.querySelector('[data-bd-set="' + kind + '"]');
      return s ? s.value : '';
    }
    function apply() {
      rows.forEach(function (row) {
        row.hidden = filters.some(function (f) { return f.value && value(row, f.getAttribute('data-bd-filter')) !== f.value; });
      });
    }
    filters.forEach(function (f) {
      var kind = f.getAttribute('data-bd-filter'), seen = {};
      rows.forEach(function (row) { var v = value(row, kind); if (v) seen[v] = true; });
      Object.keys(seen).sort().forEach(function (v) { var o = el('option', null, v); o.value = v; f.append(o); });
      var kept = '';
      try { kept = localStorage.getItem(keys[kind]) || ''; } catch (e) {}
      f.value = seen[kept] ? kept : '';
      f.addEventListener('change', function () {
        try { localStorage.setItem(keys[kind], f.value); } catch (e) {}
        apply();
      });
    });
    apply();
    rows.forEach(function (row) {
      var id = row.getAttribute('data-bd-row');
      row.querySelectorAll('[data-bd-set]').forEach(function (sel) {
        var kind = sel.getAttribute('data-bd-set'), was = sel.value, body;
        sel.disabled = false;
        sel.addEventListener('change', function () {
          body = {}; body[kind] = sel.value;
          send(base + id + '/' + kind, body).then(function () { was = sel.value; say('Row ' + id + ': ' + kind + ' saved.'); })
            .catch(function (e) { sel.value = was; say('Not saved: ' + e.message); });
        });
      });
      var cell = row.querySelector('[data-bd-comment]');
      cell.addEventListener('click', function (e) {
        var a = e.target.closest('a');
        if (!a) return;
        e.preventDefault();
        window.open(a.href, '_blank', 'noopener');
      });
      cell.addEventListener('blur', function () {
        var next = cell.innerText;
        if (next === cell.getAttribute('data-original')) return;
        send(base + id + '/comment', { comment: next }).then(function () { cell.setAttribute('data-original', next); say('Row ' + id + ': comment saved.'); })
          .catch(function (e) { say('Not saved: ' + e.message); });
      });
      var rm = row.querySelector('[data-bd-remove]');
      rm.disabled = false;
      twice(rm, 'Remove?', function () {
        send(base + id, null, 'DELETE').then(function () {
          rows.splice(rows.indexOf(row), 1);
          row.remove();
          say('Row ' + id + ' removed.');
        }).catch(function (e) { say('Not removed: ' + e.message); });
      });
    });
  });
})();
