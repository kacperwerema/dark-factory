// The post-mortem queue: each group's buttons act on its ticked rows (a
// group of copies starts with every copy ticked: one answer covers it). The
// first click asks, the second posts {act, items: [{file, id}], note, sha}
// to …/postmortems/mark, or {items} to …/postmortems/undo for Marked lately's
// Undo. Only the owner's browser passes (the server refuses curl and
// agents). Each row shows its own outcome; the page reloads when nothing
// failed.
(function () {
    'use strict';
    var root = document.querySelector('[data-pmq-root]');
    if (!root) { return; }
    var words = { agree: 'Agree', refuse: 'Refuse', overtaken: 'Overtaken', undo: 'Undo' };
    var doneWords = { agree: 'Applied', refuse: 'Refuse', overtaken: 'Overtaken', undo: 'Reopened' };
    function ticked(group) {
        return Array.prototype.filter.call(group.querySelectorAll('[data-pmq-row]'), function (row) {
            var box = row.querySelector('[data-pmq-tick]');
            return box.checked && !box.disabled;
        });
    }
    // refresh puts the ticked count back on the group's buttons, which ends
    // a waiting confirm: what it asked about has changed.
    function refresh(group) {
        var n = ticked(group).length;
        group.querySelectorAll('[data-pmq-act]').forEach(function (b) {
            delete b.dataset.armed;
            b.textContent = words[b.dataset.pmqAct] + ' ' + n;
            b.disabled = n === 0;
        });
    }
    function show(row, text, ok) {
        var msg = row.querySelector('[data-pmq-msg]');
        msg.textContent = text;
        msg.className = 'wb-ny-msg wb-pmq-msg ' + (ok ? 'wb-ny-msg--ok' : 'wb-ny-msg--err');
    }
    function post(group, btn) {
        var rows = ticked(group);
        var act = btn.dataset.pmqAct;
        var undo = act === 'undo';
        var sha = group.querySelector('[data-pmq-sha]');
        var note = group.querySelector('[data-pmq-note]');
        var failed = undo ? 'Not undone: ' : 'Not marked: ';
        btn.disabled = true;
        fetch(undo ? root.dataset.undoUrl : root.dataset.markUrl, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Accept': 'application/json' },
            body: JSON.stringify({
                act: act, note: note ? note.value : '', sha: sha ? sha.value : '',
                items: rows.map(function (r) { return { file: r.dataset.file, id: r.dataset.id }; })
            })
        }).then(function (r) {
            return r.json().catch(function () { return { error: r.statusText }; }).then(function (j) { return { ok: r.ok, j: j }; });
        }).then(function (res) {
            if (!res.ok) {
                rows.forEach(function (r) { show(r, failed + (res.j.error || 'the server refused it') + '.', false); });
                refresh(group);
                return;
            }
            (res.j.outcomes || []).forEach(function (o, i) {
                var row = rows[i];
                if (o.error) { show(row, failed + o.error + '.', false); return; }
                show(row, doneWords[act] + ': ' + o.line, true);
                row.classList.add('wb-pmq-row--done');
                row.querySelector('[data-pmq-tick]').disabled = true;
            });
            refresh(group);
            if (res.j.ok) { setTimeout(function () { window.location.reload(); }, 1200); }
        }).catch(function (err) {
            rows.forEach(function (r) { show(r, failed + err + '.', false); });
            refresh(group);
        });
    }
    root.addEventListener('click', function (ev) {
        var group = ev.target.closest('[data-pmq-group]');
        if (!group) { return; }
        var btn = ev.target.closest('[data-pmq-act]');
        if (!btn || btn.disabled) { return; }
        if (btn.dataset.armed) { post(group, btn); return; }
        refresh(group);
        btn.dataset.armed = '1';
        btn.textContent = 'Confirm: ' + words[btn.dataset.pmqAct].toLowerCase() + ' ' + ticked(group).length;
    });
    root.addEventListener('change', function (ev) {
        var group = ev.target.closest('[data-pmq-group]');
        if (!group) { return; }
        if (ev.target.matches('[data-pmq-all]')) {
            group.querySelectorAll('[data-pmq-tick]').forEach(function (b) { if (!b.disabled) { b.checked = ev.target.checked; } });
            refresh(group);
            return;
        }
        if (ev.target.matches('[data-pmq-tick]')) { refresh(group); }
    });
    root.addEventListener('input', function (ev) {
        if (ev.target.matches('[data-pmq-note], [data-pmq-sha]')) { refresh(ev.target.closest('[data-pmq-group]')); }
    });
    root.querySelectorAll('[data-pmq-group]').forEach(refresh);

    function send(url, body) {
        return fetch(url, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Accept': 'application/json' },
            body: JSON.stringify(body)
        }).then(function (r) {
            return r.json().catch(function () { return { error: r.statusText }; }).then(function (j) { return { ok: r.ok, j: j }; });
        }).catch(function (err) { return { ok: false, j: { error: err.message } }; });
    }
    function say(el, text, ok) {
        el.textContent = text;
        el.className = 'wb-ny-msg ' + (ok ? 'wb-ny-msg--ok' : 'wb-ny-msg--err');
    }

    // Apply defaults to all (the server renders it for the owner's browser
    // only): the confirm counts what the age box leaves, and the POST carries
    // those of the actions the page loaded, so a later one stays open.
    var open = root.querySelector('[data-pmd-open]');
    var box = root.querySelector('[data-pmd]');
    if (open && box) {
        var items = [];
        try { items = JSON.parse(box.dataset.items || '[]'); } catch (e) { items = []; }
        var days = box.querySelector('[data-pmd-days]');
        var go = box.querySelector('[data-pmd-go]');
        var msg = box.querySelector('[data-pmd-msg]');
        var picked = function () {
            var n = parseInt(days.value, 10);
            if (!(n > 0)) { return items; }
            var cut = Date.now() / 1000 - n * 86400;
            return items.filter(function (it) { return it.since && it.since < cut; });
        };
        var count = function () {
            var list = picked();
            var named = list.filter(function (it) { return it.named; }).length;
            box.querySelector('[data-pmd-n]').textContent = list.length;
            box.querySelector('[data-pmd-refused]').textContent = list.length - named;
            box.querySelector('[data-pmd-named]').textContent = named;
            box.querySelector('[data-pmd-left]').textContent = list.length === items.length
                ? '— empty: every open action shown' : '— ' + (items.length - list.length) + ' stay open';
            go.textContent = 'Refuse ' + list.length + ' by default';
            go.disabled = list.length === 0;
        };
        open.disabled = false;
        open.addEventListener('click', function () { box.hidden = false; count(); go.focus(); });
        days.addEventListener('input', count);
        box.querySelector('[data-pmd-cancel]').addEventListener('click', function () { box.hidden = true; open.focus(); });
        go.addEventListener('click', function () {
            var list = picked().map(function (it) { return { file: it.file, id: it.id, hash: it.hash }; });
            go.disabled = true;
            say(msg, 'Refusing…', true);
            send(box.dataset.url, { items: list, words: box.querySelector('[data-pmd-words]').value.trim() }).then(function (res) {
                if (!res.ok) {
                    go.disabled = false;
                    say(msg, 'Not recorded: ' + (res.j.error || 'the server refused it') + '.', false);
                    return;
                }
                location.href = location.pathname + '?defaulted=' + res.j.refused + '&posts=' + res.j.posts + '&skipped=' + (res.j.skipped || []).length;
            });
        });
    }

    // Undo all of one default run: the second click posts its tag.
    root.querySelectorAll('[data-pmd-undo]').forEach(function (btn) {
        btn.addEventListener('click', function () {
            var row = btn.closest('[data-pmd-batch]');
            if (!btn.dataset.armed) {
                btn.dataset.armed = '1';
                btn.textContent = 'Confirm: undo all ' + btn.dataset.count;
                return;
            }
            btn.disabled = true;
            send(root.dataset.undoUrl, { batch: row.dataset.pmdBatch }).then(function (res) {
                var msg = row.querySelector('[data-pmd-msg]');
                var bad = (res.j.outcomes || []).filter(function (o) { return o.error; }).length;
                if (!res.ok || bad) {
                    btn.disabled = false;
                    say(msg, 'Not undone: ' + (res.j.error || bad + ' could not be reopened, reload') + '.', false);
                    return;
                }
                say(msg, 'Reopened ' + res.j.outcomes.length + '.', true);
                location.href = location.pathname;
            });
        });
    });

    // The timed default: days, or 0 for off.
    var after = root.querySelector('[data-pmd-after]');
    if (after) {
        var set = function (n) {
            send(after.dataset.url, { days: n }).then(function (res) {
                if (res.ok) { location.href = location.pathname; return; }
                say(after.querySelector('[data-pmd-msg]'), 'Not set: ' + (res.j.error || 'the server refused it') + '.', false);
            });
        };
        after.querySelector('[data-pmd-after-save]').addEventListener('click', function () {
            var n = parseInt(after.querySelector('[data-pmd-after-days]').value, 10);
            if (!(n > 0)) {
                say(after.querySelector('[data-pmd-msg]'), 'Not set: how many days?', false);
                return;
            }
            set(n);
        });
        var off = after.querySelector('[data-pmd-after-off]');
        if (off) { off.addEventListener('click', function () { set(0); }); }
    }
})();
