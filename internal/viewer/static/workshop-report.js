// The Report's Epics card (templates/_workshop_report.html, wb/epics). The
// card works without this file: it shows every open epic, the folds are
// <details>. This adds the tabs, the Version select and the text filter,
// and remembers them and the folds per project in localStorage, which may
// throw, under report-epics:<project> as {tab, version, q, open}.
(function () {
    var card = document.querySelector('[data-testid="report.epics"]');
    if (!card) return;
    var key = 'report-epics:' + card.dataset.project;
    var prefs = {};
    try { prefs = JSON.parse(localStorage.getItem(key)) || {}; } catch (e) { prefs = {}; }
    if (typeof prefs.open !== 'object' || !prefs.open) prefs.open = {};
    function save() { try { localStorage.setItem(key, JSON.stringify(prefs)); } catch (e) {} }
    function each(root, sel, fn) { Array.prototype.forEach.call(root.querySelectorAll(sel), fn); }

    var filter = card.querySelector('[data-testid="report.epics.filter"]');
    var select = card.querySelector('[data-testid="report.epics.version"]');
    var empty = card.querySelector('[data-testid="report.epics.empty"]');
    var panels = Array.prototype.slice.call(card.querySelectorAll('.wb-repics-panel'));

    // data-was is the state this script set (or the parser: <details open>
    // fires toggle on load), so only a real click is saved. A text filter
    // opens folds for now, without saving that.
    function setOpen(d, open) { d.dataset.was = open ? '1' : ''; d.open = open; }
    function remembered(d) {
        var k = d.dataset.fold;
        return Object.prototype.hasOwnProperty.call(prefs.open, k) ? !!prefs.open[k] : !!d.dataset.defaultOpen;
    }
    each(card, 'details[data-fold]', function (d) {
        d.dataset.defaultOpen = d.open ? '1' : '';
        setOpen(d, remembered(d));
        d.addEventListener('toggle', function () {
            if (d.open === !!d.dataset.was) return;
            d.dataset.was = d.open ? '1' : '';
            delete d.dataset.filterOpened;
            prefs.open[d.dataset.fold] = d.open;
            save();
            // An area folds in every version panel at once.
            each(card, 'details[data-fold]', function (o) {
                if (o !== d && o.dataset.fold === d.dataset.fold) setOpen(o, d.open);
            });
        });
    });

    var tab = ['active', 'not_started', 'all'].indexOf(prefs.tab) >= 0 ? prefs.tab : 'all';
    var version = select ? select.value : panels[0].dataset.version;
    if (select && panels.some(function (p) { return p.dataset.version === prefs.version; })) version = prefs.version;
    var q = typeof prefs.q === 'string' ? prefs.q : '';

    function filterFold(d, needle, on) {
        if (needle) {
            if (on && !d.open) { setOpen(d, true); d.dataset.filterOpened = '1'; }
        } else if (d.dataset.filterOpened) {
            delete d.dataset.filterOpened;
            setOpen(d, remembered(d));
        }
    }

    function apply() {
        var needle = q.trim().toLowerCase(), shown = 0;
        panels.forEach(function (p) {
            p.hidden = p.dataset.version !== version;
            if (p.hidden) return;
            card.querySelector('[data-count="active"]').textContent = p.dataset.active;
            card.querySelector('[data-count="not_started"]').textContent = p.dataset.notStarted;
            card.querySelector('[data-count="all"]').textContent = (+p.dataset.active) + (+p.dataset.notStarted);
            each(p, '.wb-repics-area', function (area) {
                var started = area.dataset.started === 'true';
                var areaHit = !needle || area.dataset.area.indexOf(needle) >= 0;
                var any = false;
                each(area, '.wb-repics-epic', function (row) {
                    var rowStarted = row.dataset.started === 'true';
                    // Active hides the not-started epics of an active area;
                    // an area with nothing started still lists its epics.
                    var byTab = tab === 'all' || (tab === 'active' ? rowStarted || !started : !rowStarted);
                    row.hidden = !(byTab && (areaHit || row.dataset.filter.toLowerCase().indexOf(needle) >= 0));
                    if (!row.hidden) any = true;
                });
                each(area, '.wb-repics-more', function (more) {
                    var on = !!more.querySelector('.wb-repics-epic:not([hidden])');
                    more.hidden = !on;
                    filterFold(more, needle, on);
                });
                area.hidden = !any;
                if (any) shown++;
                filterFold(area, needle, any);
            });
        });
        empty.hidden = shown > 0;
        each(card, '[data-tab]', function (b) {
            var on = b.dataset.tab === tab;
            b.setAttribute('aria-pressed', on ? 'true' : 'false');
            b.classList.toggle('wb-seg-item--on', on);
        });
        if (select) select.value = version;
        if (filter.value !== q) filter.value = q;
    }

    each(card, '[data-tab]', function (b) {
        b.addEventListener('click', function () { tab = prefs.tab = b.dataset.tab; save(); apply(); });
    });
    if (select) select.addEventListener('change', function () { version = prefs.version = select.value; save(); apply(); });
    filter.addEventListener('input', function () { q = prefs.q = filter.value; save(); apply(); });
    apply();
})();
