// Task list client app. The server only stores an opaque (optionally encrypted)
// JSON blob, so all task semantics live here: virtual rollover of unfinished
// tasks, overdue urgency, daily habits with streaks, history, and multi-device
// merging. Booted from the data injected by tasks.html (window.BOOT).

const CURRENT_SCHEMA = 1;
const SAVE_DEBOUNCE_MS = 800;
const TOMBSTONE_TTL_MS = 60 * 24 * 60 * 60 * 1000;
const RECENTS_KEY = 'seqre-task-lists';

const state = {
    doc: null,
    baseVersion: 0,
    key: null,         // CryptoKey when the list is encrypted and unlocked
    dirty: false,
    saving: false,
    readOnly: false,
    view: 'today',     // 'today' | 'history'
    historyDate: null,
    renderedDate: null,
    saveTimer: null,
    expiresAt: 0,      // ms epoch; every save pushes it 90 days out again
};

// ===== Date utilities (local calendar dates as "YYYY-MM-DD" strings) =====

function localDateStr(d = new Date()) {
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

function dateToUTCms(s) {
    const [y, m, d] = s.split('-').map(Number);
    return Date.UTC(y, m - 1, d);
}

function diffDays(a, b) {
    return Math.round((dateToUTCms(b) - dateToUTCms(a)) / 86400000);
}

function addDays(s, n) {
    const d = new Date(dateToUTCms(s) + n * 86400000);
    return `${d.getUTCFullYear()}-${String(d.getUTCMonth() + 1).padStart(2, '0')}-${String(d.getUTCDate()).padStart(2, '0')}`;
}

function formatDay(s) {
    return new Date(dateToUTCms(s)).toLocaleDateString(undefined, {
        weekday: 'long', month: 'short', day: 'numeric', timeZone: 'UTC',
    });
}

// ===== Document operations =====

function migrateDoc(doc) {
    if (typeof doc.schema !== 'number' || !Array.isArray(doc.tasks)) {
        throw new Error('Not a task list document');
    }
    if (doc.schema > CURRENT_SCHEMA) {
        state.readOnly = true;
        return doc;
    }
    // Future migrations: while (doc.schema < CURRENT_SCHEMA) { ... doc.schema++ }
    return doc;
}

function newTaskId() {
    const chars = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_';
    const bytes = crypto.getRandomValues(new Uint8Array(12));
    return Array.from(bytes, b => chars[b % chars.length]).join('');
}

function findTask(id) {
    return state.doc.tasks.find(t => t.id === id && !t.deleted);
}

function addTask(text, kind) {
    const task = {
        id: newTaskId(),
        kind: kind,
        text: text,
        createdOn: localDateStr(),
        deleted: false,
        updatedAt: Date.now(),
    };
    if (kind === 'once') {
        task.completedOn = null;
    } else {
        task.endedOn = null;
        task.completions = {};
    }
    state.doc.tasks.push(task);
}

function toggleOnce(id) {
    const t = findTask(id);
    if (!t) return;
    t.completedOn = t.completedOn ? null : localDateStr();
    t.updatedAt = Date.now();
}

function toggleDaily(id, date) {
    const t = findTask(id);
    if (!t) return;
    const done = t.completions[date] && t.completions[date].done;
    // Explicit done:false entries survive merges as uncheck tombstones
    t.completions[date] = { done: !done, at: Date.now() };
    t.updatedAt = Date.now();
}

function removeTask(id) {
    const t = findTask(id);
    if (!t) return;
    if (t.kind === 'daily' && Object.values(t.completions).some(c => c.done)) {
        // Habit with history: stop it from today onward but keep its record
        t.endedOn = localDateStr();
    } else {
        t.deleted = true;
    }
    t.updatedAt = Date.now();
}

function purgeTombstones(doc) {
    doc.tasks = doc.tasks.filter(t => !(t.deleted && Date.now() - (t.updatedAt || 0) > TOMBSTONE_TTL_MS));
}

// ===== Selectors (derived views, never stored) =====

function todayOneOffs(doc, today) {
    return doc.tasks.filter(t => t.kind === 'once' && !t.deleted &&
        (t.createdOn === today || t.completedOn === today));
}

function overdueOneOffs(doc, today) {
    return doc.tasks
        .filter(t => t.kind === 'once' && !t.deleted && !t.completedOn && t.createdOn < today)
        .sort((a, b) => a.createdOn < b.createdOn ? -1 : 1);
}

function dailyActiveOn(t, date) {
    return t.kind === 'daily' && !t.deleted && t.createdOn <= date && (!t.endedOn || date < t.endedOn);
}

function activeDailies(doc, today) {
    return doc.tasks.filter(t => dailyActiveOn(t, today));
}

function streak(t, today) {
    let d = (t.completions[today] && t.completions[today].done) ? today : addDays(today, -1);
    let count = 0;
    while (d >= t.createdOn && t.completions[d] && t.completions[d].done) {
        count++;
        d = addDays(d, -1);
    }
    return count;
}

function bestStreak(t, today) {
    let best = 0, run = 0;
    for (let d = t.createdOn; d <= today; d = addDays(d, 1)) {
        run = (t.completions[d] && t.completions[d].done) ? run + 1 : 0;
        if (run > best) best = run;
    }
    return best;
}

// History entries for day D: a late-completed one-off appears once, under its
// due day, annotated with when it actually got done.
function historyForDay(doc, day, today) {
    const items = [];
    for (const t of doc.tasks) {
        if (t.deleted) continue;
        if (t.kind === 'once') {
            if (t.createdOn !== day) continue;
            if (!t.completedOn) {
                items.push({ task: t, status: day < today ? 'open' : 'pending' });
            } else if (t.completedOn === day) {
                items.push({ task: t, status: 'done' });
            } else {
                items.push({ task: t, status: 'late', doneOn: t.completedOn, daysLate: diffDays(day, t.completedOn) });
            }
        } else if (dailyActiveOn(t, day)) {
            const done = t.completions[day] && t.completions[day].done;
            items.push({ task: t, status: done ? 'done' : (day < today ? 'missed' : 'pending') });
        }
    }
    return items;
}

function earliestDate(doc) {
    let min = null;
    for (const t of doc.tasks) {
        if (t.deleted) continue;
        if (!min || t.createdOn < min) min = t.createdOn;
    }
    return min;
}

function weekStats(doc, today) {
    let due = 0, done = 0;
    for (let i = 6; i >= 0; i--) {
        for (const item of historyForDay(doc, addDays(today, -i), today)) {
            if (item.status === 'pending') continue;
            due++;
            if (item.status === 'done' || item.status === 'late') done++;
        }
    }
    return { due, done };
}

// ===== Multi-device merge =====

function mergeTask(a, b) {
    const winner = (b.updatedAt || 0) >= (a.updatedAt || 0) ? b : a;
    const merged = { ...winner };
    if (a.kind === 'daily' && b.kind === 'daily') {
        merged.completions = { ...(a.completions || {}) };
        for (const [date, entry] of Object.entries(b.completions || {})) {
            const cur = merged.completions[date];
            if (!cur || (entry.at || 0) > (cur.at || 0)) merged.completions[date] = entry;
        }
    }
    return merged;
}

function mergeDocs(remote, local) {
    const byId = new Map();
    for (const t of remote.tasks) byId.set(t.id, t);
    for (const t of local.tasks) {
        const r = byId.get(t.id);
        byId.set(t.id, r ? mergeTask(r, t) : t);
    }
    const newer = (local.updatedAt || 0) >= (remote.updatedAt || 0) ? local : remote;
    return {
        schema: Math.max(remote.schema, local.schema),
        name: newer.name,
        updatedAt: newer.updatedAt || 0,
        tasks: [...byId.values()],
    };
}

// ===== Sync engine =====

function setStatus(status) {
    const dot = document.getElementById('sync-dot');
    const label = document.getElementById('sync-label');
    const styles = {
        saved: ['bg-dr-emerald dark:bg-dr-emerald-dark', 'Saved'],
        saving: ['bg-dr-orange dark:bg-dr-orange-dark animate-pulse', 'Saving…'],
        offline: ['bg-dr-text-muted dark:bg-dr-text-muted-dark', 'Offline, will retry'],
        conflict: ['bg-dr-red dark:bg-dr-red-dark', 'Sync conflict, refresh the page'],
        readonly: ['bg-dr-text-muted dark:bg-dr-text-muted-dark', 'Read-only'],
    };
    const [cls, text] = styles[status];
    dot.className = 'inline-block w-2 h-2 rounded-full ' + cls;
    label.textContent = text;
}

// A long list needs the space the CSS headroom would otherwise waste, so give it
// only a share of what is actually spare. Runs once on load: recomputing as tasks
// are added or removed would shift the whole page under the user's cursor.
function fitHeadroom() {
    if (window.innerWidth < 640) return; // below sm: the headroom rule doesn't apply
    const style = getComputedStyle(document.body);
    const floor = parseFloat(style.paddingBottom);
    const spare = window.innerHeight - document.getElementById('page').offsetHeight - floor;
    const headroom = Math.min(parseFloat(style.paddingTop), Math.max(floor, spare * 0.8));
    document.body.style.paddingTop = `${Math.round(headroom)}px`;
}

function setExpiry(iso) {
    const t = Date.parse(iso || '');
    if (isNaN(t)) return;
    state.expiresAt = t;
    renderExpiry();
}

function renderExpiry() {
    if (!state.expiresAt) return;
    const days = Math.max(0, Math.ceil((state.expiresAt - Date.now()) / 86400000));
    document.getElementById('expiry-note').textContent =
        `Deletes in ${days} ${days === 1 ? 'day' : 'days'} of inactivity`;
}

async function serializeDoc() {
    const json = JSON.stringify(state.doc);
    return state.key ? await encrypt(json, state.key) : json;
}

async function decodeDoc(data) {
    const json = state.key ? await decrypt(data, state.key) : data;
    return JSON.parse(json);
}

function scheduleSave() {
    if (state.readOnly) return;
    state.dirty = true;
    setStatus('saving');
    clearTimeout(state.saveTimer);
    state.saveTimer = setTimeout(doSave, SAVE_DEBOUNCE_MS);
}

async function pullAndMerge() {
    const res = await fetch(`/api/tasks/${BOOT.id}`, { cache: 'no-store' });
    if (!res.ok) throw new Error('refetch failed: ' + res.status);
    const body = await res.json();
    state.doc = mergeDocs(await decodeDoc(body.data), state.doc);
    state.baseVersion = body.version;
    setExpiry(body.expiresAt);
    render();
}

async function doSave() {
    if (state.saving || !state.dirty || state.readOnly) return;
    state.saving = true;
    try {
        for (let attempt = 0; attempt < 3; attempt++) {
            state.dirty = false;
            purgeTombstones(state.doc);
            const res = await fetch(`/api/tasks/${BOOT.id}`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ data: await serializeDoc(), version: state.baseVersion }),
            });
            if (res.ok) {
                const body = await res.json();
                state.baseVersion = body.version;
                setExpiry(body.expiresAt);
                setStatus(state.dirty ? 'saving' : 'saved');
                if (state.dirty) setTimeout(doSave, 0);
                return;
            }
            if (res.status === 409) {
                await pullAndMerge();
                state.dirty = true;
                continue;
            }
            throw new Error('save failed: ' + res.status);
        }
        setStatus('conflict');
    } catch (err) {
        console.error('Save failed:', err);
        state.dirty = true;
        setStatus('offline');
    } finally {
        state.saving = false;
    }
}

function flushSave() {
    if (!state.dirty || state.readOnly || !state.doc) return;
    // Best effort on page hide; encryption is async so this may not always land
    serializeDoc().then(data => fetch(`/api/tasks/${BOOT.id}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ data: data, version: state.baseVersion }),
        keepalive: true,
    })).catch(() => {});
}

async function refreshFromServer() {
    if (!state.doc || state.saving) return;
    try {
        const res = await fetch(`/api/tasks/${BOOT.id}`, { cache: 'no-store' });
        if (!res.ok) return;
        const body = await res.json();
        setExpiry(body.expiresAt);
        if (body.version > state.baseVersion) {
            state.doc = mergeDocs(await decodeDoc(body.data), state.doc);
            state.baseVersion = body.version;
            render();
            if (state.dirty) scheduleSave();
        }
    } catch { /* offline is fine, autosave will retry */ }
}

// ===== Recent lists (localStorage) =====

function rememberList() {
    try {
        const recents = JSON.parse(localStorage.getItem(RECENTS_KEY) || '[]')
            .filter(e => e.id !== BOOT.id);
        recents.unshift({
            id: BOOT.id,
            name: (!BOOT.encrypted && state.doc) ? state.doc.name : undefined,
            encrypted: BOOT.encrypted,
            lastOpened: Date.now(),
        });
        localStorage.setItem(RECENTS_KEY, JSON.stringify(recents.slice(0, 20)));
    } catch { /* private browsing etc. */ }
}

// ===== Rendering =====

function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text; // user text only ever via textContent
    return node;
}

function taskRow(t, { checked, onToggle, badge, badgeClass, muted }) {
    const row = el('div', 'flex items-center gap-3 py-2 group');

    const checkbox = document.createElement('input');
    checkbox.type = 'checkbox';
    checkbox.checked = checked;
    checkbox.disabled = state.readOnly;
    checkbox.className = 'w-4 h-4 rounded accent-dr-emerald dark:accent-dr-emerald-dark shrink-0';
    checkbox.addEventListener('change', onToggle);
    row.appendChild(checkbox);

    const text = el('span', 'flex-1 min-w-0 break-words text-dr-text-heading dark:text-dr-text-heading-dark', t.text);
    if (checked || muted) text.className += ' line-through opacity-50';
    row.appendChild(text);

    if (badge) {
        row.appendChild(el('span', 'text-xs px-2 py-0.5 rounded-full whitespace-nowrap ' + badgeClass, badge));
    }

    if (!state.readOnly) {
        const del = el('button', 'opacity-0 group-hover:opacity-100 focus:opacity-100 transition-opacity text-dr-text-muted dark:text-dr-text-muted-dark hover:text-dr-red dark:hover:text-dr-red-dark px-1', '×');
        del.title = t.kind === 'daily' ? 'Stop this daily task' : 'Delete task';
        del.setAttribute('aria-label', del.title);
        del.addEventListener('click', () => { removeTask(t.id); scheduleSave(); render(); });
        row.appendChild(del);
    }

    return row;
}

function renderToday() {
    const today = localDateStr();
    const doc = state.doc;

    document.getElementById('date-title').textContent = formatDay(today);

    // Overdue
    const overdue = overdueOneOffs(doc, today);
    const overdueSection = document.getElementById('overdue-section');
    const overdueItems = document.getElementById('overdue-items');
    overdueItems.replaceChildren();
    overdueSection.classList.toggle('hidden', overdue.length === 0);
    for (const t of overdue) {
        const days = diffDays(t.createdOn, today);
        const urgent = days >= 3;
        overdueItems.appendChild(taskRow(t, {
            checked: false,
            onToggle: () => { toggleOnce(t.id); scheduleSave(); render(); },
            badge: days === 1 ? '1 day overdue' : `${days} days overdue`,
            badgeClass: urgent
                ? 'bg-dr-red/10 text-dr-red dark:text-dr-red-dark font-medium'
                : 'bg-dr-orange/10 text-dr-orange dark:text-dr-orange-dark',
        }));
    }

    // Today's one-offs
    const todayItems = document.getElementById('today-items');
    todayItems.replaceChildren();
    const oneOffs = todayOneOffs(doc, today);
    for (const t of oneOffs) {
        todayItems.appendChild(taskRow(t, {
            checked: !!t.completedOn,
            onToggle: () => { toggleOnce(t.id); scheduleSave(); render(); },
        }));
    }

    // Dailies
    const dailies = activeDailies(doc, today);
    const dailySection = document.getElementById('daily-section');
    const dailyItems = document.getElementById('daily-items');
    dailyItems.replaceChildren();
    dailySection.classList.toggle('hidden', dailies.length === 0);
    for (const t of dailies) {
        const done = t.completions[today] && t.completions[today].done;
        const count = streak(t, today);
        dailyItems.appendChild(taskRow(t, {
            checked: !!done,
            onToggle: () => { toggleDaily(t.id, today); scheduleSave(); render(); },
            badge: count > 0 ? `🔥 ${count}` : undefined,
            badgeClass: done
                ? 'bg-dr-bg-subtle dark:bg-dr-bg-subtle-dark text-dr-emerald dark:text-dr-emerald-dark font-medium'
                : 'bg-dr-bg-subtle dark:bg-dr-bg-subtle-dark text-dr-text-gray dark:text-dr-text-gray-light',
        }));
    }

    const empty = document.getElementById('today-empty');
    empty.classList.toggle('hidden', overdue.length + oneOffs.length + dailies.length > 0);
}

function renderHistory() {
    const today = localDateStr();
    const day = state.historyDate;
    const doc = state.doc;

    document.getElementById('history-date-title').textContent = formatDay(day);

    const earliest = earliestDate(doc);
    document.getElementById('history-prev').disabled = !earliest || day <= earliest;
    document.getElementById('history-next').disabled = day >= today;

    const items = historyForDay(doc, day, today);
    const container = document.getElementById('history-items');
    container.replaceChildren();

    if (items.length === 0) {
        container.appendChild(el('p', 'text-sm text-dr-text-muted dark:text-dr-text-muted-dark py-2', 'Nothing planned this day.'));
    }

    let due = 0, done = 0;
    for (const item of items) {
        if (item.status !== 'pending') due++;
        if (item.status === 'done' || item.status === 'late') done++;

        const row = el('div', 'flex items-center gap-3 py-2');
        const glyphs = {
            done: ['✓', 'text-dr-emerald dark:text-dr-emerald-dark'],
            late: ['✓', 'text-dr-orange dark:text-dr-orange-dark'],
            missed: ['✗', 'text-dr-red dark:text-dr-red-dark'],
            open: ['○', 'text-dr-orange dark:text-dr-orange-dark'],
            pending: ['○', 'text-dr-text-muted dark:text-dr-text-muted-dark'],
        };
        const [glyph, glyphClass] = glyphs[item.status];
        row.appendChild(el('span', 'w-4 text-center shrink-0 ' + glyphClass, glyph));

        const text = el('span', 'flex-1 min-w-0 break-words text-dr-text-heading dark:text-dr-text-heading-dark', item.task.text);
        if (item.status === 'missed' || item.status === 'open') text.className += ' opacity-60';
        row.appendChild(text);

        let note;
        if (item.status === 'late') {
            note = `done ${formatDay(item.doneOn)} (${item.daysLate === 1 ? '1 day' : item.daysLate + ' days'} late)`;
        } else if (item.status === 'open') {
            note = 'still open';
        } else if (item.status === 'missed') {
            note = 'missed';
        }
        if (note) row.appendChild(el('span', 'text-xs text-dr-text-muted dark:text-dr-text-muted-dark whitespace-nowrap', note));

        container.appendChild(row);
    }

    document.getElementById('history-day-stat').textContent = due > 0 ? `${done}/${due} done` : '';

    const week = weekStats(doc, today);
    const best = Math.max(0, ...doc.tasks.filter(t => t.kind === 'daily' && !t.deleted).map(t => bestStreak(t, today)));
    const parts = [];
    if (week.due > 0) parts.push(`7-day completion: ${Math.round(100 * week.done / week.due)}%`);
    if (best > 0) parts.push(`best streak: 🔥 ${best}`);
    document.getElementById('history-stats').textContent = parts.join(' · ');
}

function render() {
    state.renderedDate = localDateStr();

    const nameInput = document.getElementById('list-name');
    if (document.activeElement !== nameInput) nameInput.value = state.doc.name || '';

    document.getElementById('today-view').classList.toggle('hidden', state.view !== 'today');
    document.getElementById('history-view').classList.toggle('hidden', state.view !== 'history');
    document.getElementById('kind-options').classList.toggle('hidden', state.view !== 'today' || state.readOnly);
    document.getElementById('history-toggle').textContent = state.view === 'today' ? 'History' : 'Today';

    if (state.view === 'today') renderToday();
    else renderHistory();

    if (state.readOnly) {
        setStatus('readonly');
        document.getElementById('readonly-banner').classList.remove('hidden');
        document.getElementById('add-form').classList.add('hidden');
    }
}

// ===== Boot & unlock =====

function keyCacheName() {
    return `seqre-task-key-${BOOT.id}`;
}

async function startApp(doc) {
    state.doc = migrateDoc(doc);
    state.baseVersion = BOOT.version;
    setExpiry(BOOT.expiresAt);
    rememberList();

    document.getElementById('password-gate').classList.add('hidden');
    document.getElementById('app').classList.remove('hidden');

    setStatus('saved');
    render();
    requestAnimationFrame(fitHeadroom);
    document.getElementById('task-input').focus();
}

async function tryUnlock(password, remember) {
    const errorEl = document.getElementById('gate-error');
    const btn = document.getElementById('unlock-btn');
    btn.disabled = true;
    btn.textContent = 'Deriving key…';
    errorEl.classList.add('hidden');
    try {
        const key = await deriveKeyFromPassword(password, BOOT.salt, BOOT.kdfIterations);
        const json = await decrypt(BOOT.data, key); // wrong password -> GCM OperationError
        state.key = key;
        const exported = await exportKey(key);
        try {
            sessionStorage.setItem(keyCacheName(), exported);
            if (remember) localStorage.setItem(keyCacheName(), exported);
        } catch { /* private browsing */ }
        await startApp(JSON.parse(json));
    } catch (err) {
        console.error('Unlock failed:', err);
        errorEl.textContent = 'Wrong password, try again.';
        errorEl.classList.remove('hidden');
    } finally {
        btn.disabled = false;
        btn.textContent = 'Unlock';
    }
}

async function boot() {
    if (!BOOT.encrypted) {
        await startApp(JSON.parse(BOOT.data));
        return;
    }

    let cached = null;
    try {
        cached = sessionStorage.getItem(keyCacheName()) || localStorage.getItem(keyCacheName());
    } catch { }
    if (cached) {
        try {
            const key = await importKey(cached);
            const json = await decrypt(BOOT.data, key);
            state.key = key;
            await startApp(JSON.parse(json));
            return;
        } catch {
            // stale/invalid cached key: fall through to the password gate
            try {
                sessionStorage.removeItem(keyCacheName());
                localStorage.removeItem(keyCacheName());
            } catch { }
        }
    }

    document.getElementById('password-gate').classList.remove('hidden');
    document.getElementById('gate-password').focus();
}

// ===== Wire up UI events =====

function initTasksApp() {
    document.getElementById('gate-form').addEventListener('submit', e => {
        e.preventDefault();
        tryUnlock(document.getElementById('gate-password').value, document.getElementById('gate-remember').checked);
    });

    document.getElementById('add-form').addEventListener('submit', e => {
        e.preventDefault();
        const input = document.getElementById('task-input');
        const text = input.value.trim();
        if (!text || state.readOnly) return;
        const kind = document.querySelector('input[name="task-kind"]:checked').value;
        addTask(text, kind);
        input.value = '';
        input.focus();
        scheduleSave();
        render();
    });

    document.getElementById('list-name').addEventListener('input', e => {
        if (state.readOnly) return;
        state.doc.name = e.target.value;
        state.doc.updatedAt = Date.now();
        rememberList();
        scheduleSave();
    });

    document.getElementById('history-toggle').addEventListener('click', () => {
        state.view = state.view === 'today' ? 'history' : 'today';
        state.historyDate = localDateStr();
        render();
    });

    document.getElementById('history-prev').addEventListener('click', () => {
        state.historyDate = addDays(state.historyDate, -1);
        render();
    });

    document.getElementById('history-next').addEventListener('click', () => {
        state.historyDate = addDays(state.historyDate, 1);
        render();
    });

    // Share modal
    const shareModal = document.getElementById('share-modal');
    document.getElementById('share-btn').addEventListener('click', () => {
        shareModal.classList.remove('hidden');
        document.getElementById('share-link').value = location.origin + '/t/' + BOOT.id;
        const qrContainer = document.getElementById('qr-container');
        if (!qrContainer.hasChildNodes()) {
            const qr = qrcode(0, 'M');
            qr.addData(location.origin + '/t/' + BOOT.id);
            qr.make();
            qrContainer.innerHTML = qr.createSvgTag({ cellSize: 4, margin: 3 });
            const svg = qrContainer.querySelector('svg');
            svg.removeAttribute('width');
            svg.removeAttribute('height');
            svg.classList.add('w-44', 'h-44');
        }
    });
    document.getElementById('share-close').addEventListener('click', () => shareModal.classList.add('hidden'));
    shareModal.addEventListener('click', e => {
        if (e.target === shareModal) shareModal.classList.add('hidden');
    });

    // Sync & date-change triggers
    window.addEventListener('focus', () => {
        if (state.doc && state.renderedDate !== localDateStr()) render();
        refreshFromServer();
    });
    document.addEventListener('visibilitychange', () => {
        if (document.hidden) flushSave();
        else refreshFromServer();
    });
    window.addEventListener('pagehide', flushSave);
    setInterval(() => {
        if (state.doc && state.renderedDate !== localDateStr()) render();
        renderExpiry();
    }, 60 * 1000);

    boot();
}

if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initTasksApp);
} else {
    initTasksApp();
}
