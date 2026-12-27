'use strict';
const $ = id => document.getElementById(id);
let categories = [], current = null, dirty = false, next = 0, loading = false;
let listed = null;  // the search the list shows; null before the first one
const form = $('mod-form');
function status(message, error = false) {
    $('cms-status').textContent = message;
    $('cms-status').dataset.error = String(error);
}
function node(tag, text) {
    const e = document.createElement(tag);
    if (text !== undefined) e.textContent = text;
    return e;
}
async function api(path, method = 'GET', body) {
    const response = await fetch(path, {
        method,
        credentials: 'same-origin',
        cache: 'no-store',
        headers: body ? {'Content-Type': 'application/json', 'X-GTMods-CMS': '1'} : {},
        body: body ? JSON.stringify(body) : undefined
    });
    let data;
    try {
        data = await response.json();
    } catch {
        throw Error('Could not read the server response.');
    }
    if (!response.ok) throw Error(data.error || 'Request failed');
    return data;
}
// The address names the open tab, search, mod and event, so Back, reload and links return to them.
const tabs = ['mods', 'categories', 'events', 'users'];
let shownAddress = location.href;
function address(changes) {
    const url = new URL(location.href);
    for (const [name, value] of Object.entries(changes)) {
        if (value) url.searchParams.set(name, value);
        else url.searchParams.delete(name);
    }
    return url.href;
}
// go adds a step for Back; with replace it corrects the current one.
function go(changes, replace = false) {
    const url = address(changes);
    if (url !== location.href) history[replace ? 'replaceState' : 'pushState'](null, '', url);
    shownAddress = url;
}
// A list entry is a link, so it also opens in a new tab; a plain click opens it here.
function card(changes, current, open) {
    const link = node('a');
    link.className = 'cms-card';
    link.href = address(changes);
    link.setAttribute('aria-current', String(current));
    link.addEventListener('click', event => {
        if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        open();
    });
    return link;
}
function markCard(list, link) {
    for (const other of list.children) other.setAttribute('aria-current', String(other === link));
}
function discard() {
    return !dirty || confirm('Discard your unsaved mod changes?');
}
function setDirty() {
    dirty = true;
    status('Unsaved changes.');
}
form.addEventListener('input', setDirty);
form.addEventListener('change', setDirty);
window.addEventListener('beforeunload', event => {
    if (window.CMSEvents?.dirty() || dirty ||
        document.querySelector(
            '#category-list form[data-dirty="true"], #new-category[data-dirty="true"]')) {
        event.preventDefault();
        event.returnValue = '';
    }
});
function field(parent, label, name, value, type = 'input') {
    const l = node('label', label), input = node(type);
    input.name = name;
    input.value = value;
    if (type === 'textarea') input.rows = 4;
    l.append(input);
    parent.append(l);
    return input;
}
async function loadCategories() {
    categories = await api('/api/v1/categories');
    renderCategories();
}
async function list(append = false) {
    if (loading) return;
    loading = true;
    try {
        const result = await api(
            '/api/v1/admin/catalog?' +
            new URLSearchParams({q: $('cms-search').value, after: append ? next : 0}));
        listed = $('cms-search').value.trim();
        if (!append) $('cms-list').replaceChildren();
        for (const m of result.mods) {
            const b = card({tab: '', event: '', mod: m.id}, current?.id === m.id, () => {
                if (!discard()) return;
                go({mod: m.id});
                markCard($('cms-list'), b);
                openMod(m.id);
            });
            b.append(
                node('strong', m.name),
                node('small', `${m.game} · ${m.status}${m.hidden ? ' · Private' : ''}`));
            $('cms-list').append(b);
        }
        next = result.next;
        $('cms-more').hidden = !next;
        if (!result.mods.length && !append)
            $('cms-list').append(node('p', 'No mods match your search.'));
    } catch (e) {
        status(e.message, true);
    } finally {
        loading = false;
    }
}
async function changeHistory(entity, key, target) {
    try {
        const rows =
            await api('/api/v1/admin/catalog-history?' + new URLSearchParams({entity, key}));
        target.replaceChildren();
        if (!rows.length) target.append(node('p', 'No editor changes yet.'));
        for (const row of rows) {
            const d = node('details');
            d.append(
                node('summary', `${row.time} UTC · ${row.admin}`),
                node(
                    'pre',
                    'Before\n' + JSON.stringify(row.before, null, 2) + '\n\nAfter\n' +
                        JSON.stringify(row.after, null, 2)));
            target.append(d);
        }
    } catch (e) {
        status(e.message, true);
    }
}
async function openMod(id) {
    try {
        status('Loading mod…');
        const m = await api('/api/v1/admin/catalog/' + id);
        current = m;
        form.hidden = false;
        $('editor-empty').hidden = true;
        $('editor-title').textContent = m.name;
        $('mod-meta').textContent =
            `${m.game} · /mods/${m.game}/${m.slug} · Owner: ${m.owner} · Moderation: ${m.status}`;
        $('public-link').href =
            '/mods/' + encodeURIComponent(m.game) + '/' + encodeURIComponent(m.slug);
        $('public-link').hidden = m.hidden || m.status !== 'approved';
        form.elements.name.value = m.name;
        form.elements.description.value = m.description;
        form.elements.catalog_hidden.checked = m.hidden;
        const select = form.elements.category;
        select.replaceChildren();
        for (const c of categories) {
            if (c.active || c.slug === m.category) {
                const option = node('option', c.label + (c.active ? '' : ' (retired)'));
                option.value = c.slug;
                select.append(option);
            }
        }
        select.value = m.category;
        $('cms-versions').replaceChildren();
        for (const v of m.versions) {
            const box = node('details');
            box.className = 'cms-version';
            box.dataset.id = v.id;
            box.open = true;
            box.append(node('summary', v.version + ' · ' + v.status));
            const label = field(box, 'Version label', 'version', v.version);
            label.maxLength = 40;
            label.required = true;
            label.pattern = '[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}';
            const notes = field(box, 'Changelog', 'changelog', v.changelog, 'textarea');
            notes.maxLength = 4000;
            const license = field(box, 'License / attribution', 'license', v.license);
            license.maxLength = 160;
            const info = node(
                'p',
                `${v.filename} · ${new Intl.NumberFormat().format(v.size_bytes)} bytes${
                    v.pcsx2 ? ' · PCSX2 texture pack' : ''}\nSHA-256: ${v.sha256}`);
            info.className = 'field-help';
            box.append(info);
            if (v.status === 'approved' && m.status === 'approved') {
                const download = node('a', 'Download ZIP');
                download.href = '/api/v1/versions/' + v.id + '/download';
                box.append(download);
            }
            $('cms-versions').append(box);
        }
        dirty = false;
        $('history-panel').hidden = false;
        changeHistory('mod', id, $('cms-history'));
        status('Loaded saved details.');
    } catch (e) {
        status(e.message, true);
    }
}
function closeMod() {
    current = null;
    dirty = false;
    form.hidden = true;
    $('history-panel').hidden = true;
    $('editor-empty').hidden = false;
    $('editor-empty').textContent = 'Choose a mod to edit its details and versions.';
    markCard($('cms-list'), null);
}
form.addEventListener('submit', async event => {
    event.preventDefault();
    if (!current) return;
    const button = $('save-mod');
    status('Saving changes…');
    button.disabled = true;
    document.querySelector('main.cms').inert = true;
    try {
        const versions = Array.from(
            $('cms-versions').children, box => ({
                                            id: Number(box.dataset.id),
                                            version: box.querySelector('[name=version]').value,
                                            changelog: box.querySelector('[name=changelog]').value,
                                            license: box.querySelector('[name=license]').value
                                        }));
        await api('/api/v1/admin/catalog/' + current.id, 'PUT', {
            name: form.elements.name.value,
            description: form.elements.description.value,
            category: form.elements.category.value,
            hidden: form.elements.catalog_hidden.checked,
            revision: current.revision,
            versions
        });
        dirty = false;
        await openMod(current.id);
        await list();
        status('Saved. Your changes are live.');
    } catch (e) {
        status(e.message, true);
    } finally {
        button.disabled = false;
        document.querySelector('main.cms').inert = false;
    }
});
$('reload-mod').addEventListener('click', () => {
    if (current && discard()) openMod(current.id);
});
$('delete-mod').addEventListener('click', async () => {
    if (!current) return;
    const {id, name, game, revision, versions} = current;
    const typed = prompt(
        `Delete “${name}” (${game}) with its ${versions.length} version(s), archives and pictures?\n` +
        'This cannot be undone. To only hide it, cancel and tick Private instead.\n\n' +
        'Type the title to delete it:');
    if (typed === null) return;
    if (typed.trim() !== name.trim()) {
        status('Not deleted: the title you typed does not match.', true);
        return;
    }
    const main = document.querySelector('main.cms');
    main.inert = true;
    status('Deleting mod…');
    try {
        await api('/api/v1/admin/catalog/' + id, 'DELETE', {name, revision});
        closeMod();
        go({mod: ''}, true);
        $('history-panel').hidden = false;
        $('editor-empty').textContent = 'Mod deleted. Choose another mod to edit.';
        await changeHistory('mod', id, $('cms-history'));
        await list();
        status(`Deleted “${name}” (${game}).`);
    } catch (e) {
        status(e.message, true);
    } finally {
        main.inert = false;
    }
});
function renderCategories() {
    const list = $('category-list');
    const drafts = new Map(Array.from(
        list.querySelectorAll('form[data-dirty="true"]'), row => [row.dataset.slug, {
                                                              label: row.elements.label.value,
                                                              order: row.elements.sort_order.value,
                                                              active: row.elements.active.checked,
                                                              revision: row.dataset.revision
                                                          }]));
    list.replaceChildren();
    for (const c of categories) {
        const row = node('form');
        row.className = 'category-row';
        row.dataset.slug = c.slug;
        const draft = drafts.get(c.slug);
        row.dataset.revision = draft ? draft.revision : c.revision;
        row.dataset.dirty = String(Boolean(draft));
        row.addEventListener('input', () => {
            row.dataset.dirty = 'true';
        });
        row.append(node('strong', c.slug));
        const label = field(row, 'Display label', 'label', c.label);
        label.required = true;
        label.maxLength = 80;
        const order = field(row, 'Order', 'sort_order', c.sort_order);
        order.type = 'number';
        order.min = 0;
        order.max = 10000;
        order.required = true;
        const l = node('label', 'Accept new uploads '), active = node('input');
        active.type = 'checkbox';
        active.name = 'active';
        active.checked = c.active;
        if (draft) {
            label.value = draft.label;
            order.value = draft.order;
            active.checked = draft.active;
        }
        l.prepend(active);
        row.append(l);
        const save = node('button', 'Save');
        save.type = 'submit';
        const h = node('button', 'History');
        h.type = 'button';
        h.addEventListener('click', () => changeHistory('category', c.slug, $('category-history')));
        row.append(save, h);
        row.append(node('small', c.mod_count + ' mods'));
        row.addEventListener('submit', async event => {
            event.preventDefault();
            save.disabled = true;
            document.querySelector('main.cms').inert = true;
            try {
                await api('/api/v1/admin/categories/' + encodeURIComponent(c.slug), 'PUT', {
                    slug: c.slug,
                    label: label.value,
                    sort_order: Number(order.value),
                    active: active.checked,
                    revision: Number(row.dataset.revision)
                });
                row.dataset.dirty = 'false';
                await loadCategories();
                status('Category saved. Filters and upload choices are updated.');
            } catch (e) {
                status(e.message, true);
            } finally {
                save.disabled = false;
                document.querySelector('main.cms').inert = false;
            }
        });
        list.append(row);
    }
}
$('new-category').addEventListener('input', () => {
    $('new-category').dataset.dirty = 'true';
});
$('new-category').addEventListener('submit', async event => {
    event.preventDefault();
    const f = event.currentTarget, b = f.querySelector('button');
    b.disabled = true;
    document.querySelector('main.cms').inert = true;
    try {
        await api('/api/v1/admin/categories', 'POST', {
            slug: f.elements.slug.value,
            label: f.elements.label.value,
            sort_order: Number(f.elements.sort_order.value),
            active: true
        });
        f.reset();
        f.dataset.dirty = 'false';
        await loadCategories();
        status('Category added.');
    } catch (e) {
        status(e.message, true);
    } finally {
        b.disabled = false;
        document.querySelector('main.cms').inert = false;
    }
});
// The users tab: the trusted users, or with a search everyone whose name matches.
let nextUser = '', userRequest = 0;
async function listUsers(query, append = false) {
    const request = ++userRequest;
    $('user-search').value = query;
    $('users-heading').textContent = query ? `Users matching “${query}”` : 'Trusted users';
    $('user-clear').hidden = !query;
    try {
        const result = await api(
            '/api/v1/admin/users?' + new URLSearchParams({q: query, after: append ? nextUser : ''}));
        if (request !== userRequest) return;
        if (!append) {
            $('user-list').replaceChildren();
            $('user-history-panel').hidden = true;
        }
        for (const user of result.users) $('user-list').append(userRow(user));
        nextUser = result.next;
        $('user-more').hidden = !nextUser;
        if (!result.users.length && !append)
            $('user-list').append(node('p', query ? 'No user has that name.' : 'No trusted users yet.'));
    } catch (e) {
        if (request === userRequest) status(e.message, true);
    }
}
function userRow(user) {
    const row = node('div'), about = node('div'), label = node('label', 'Trusted'),
          box = node('input'), past = node('button', 'History');
    row.className = 'user-row';
    const facts = [`${user.mods} mod${user.mods === 1 ? '' : 's'}`];
    if (user.pending) facts.push(`${user.pending} waiting for approval`);
    if (user.role === 'admin') facts.push('Administrator');
    else if (user.moderator) facts.push('Moderator');
    about.append(node('strong', user.username), node('small', facts.join(' · ')));
    box.type = 'checkbox';
    box.checked = user.trusted;
    box.setAttribute('aria-label', `Trust ${user.username}`);
    label.className = 'cms-check';
    label.prepend(box);
    box.addEventListener('change', async () => {
        const trusted = box.checked;
        box.disabled = true;
        try {
            await api('/api/v1/admin/users/' + user.id, 'PUT', {trusted});
            status(
                trusted ? `${user.username} is trusted: new uploads are published without approval.` :
                          `${user.username} is no longer trusted: new uploads wait for approval.`);
        } catch (e) {
            box.checked = !trusted;
            status(e.message, true);
        } finally {
            box.disabled = false;
        }
    });
    past.type = 'button';
    past.addEventListener('click', async () => {
        $('user-history-title').textContent = 'Changes to ' + user.username;
        await changeHistory('user', user.id, $('user-history'));
        $('user-history-panel').hidden = false;
        $('user-history-panel').scrollIntoView({block: 'nearest'});
    });
    row.append(about, label, past);
    return row;
}
function searchUsers(query) {
    go({user_q: query});
    listUsers(query);
}
$('user-search-form').addEventListener('submit', event => {
    event.preventDefault();
    searchUsers($('user-search').value.trim());
});
$('user-clear').addEventListener('click', () => searchUsers(''));
$('user-more').addEventListener(
    'click', () => listUsers(new URLSearchParams(location.search).get('user_q') || '', true));
function showTab(which) {
    for (const name of tabs) {
        $(name + '-panel').hidden = which !== name;
        $('tab-' + name).setAttribute('aria-pressed', String(which === name));
    }
}
function canLeave() {
    return discard() && (!window.CMSEvents || window.CMSEvents.canLeave());
}
// Shows what the address names.
async function showAddress() {
    const wanted = new URLSearchParams(location.search);
    const which = tabs.includes(wanted.get('tab')) ? wanted.get('tab') : 'mods';
    shownAddress = location.href;
    dirty = false;
    showTab(which);
    const query = wanted.get('q') || '';
    if (listed !== query) {
        $('cms-search').value = query;
        await list();
    }
    if (which === 'mods') {
        const id = Number(wanted.get('mod'));
        if (id) await openMod(id);
        else if (current) closeMod();
        for (const link of $('cms-list').querySelectorAll('a')) {
            link.setAttribute('aria-current', String(Number(new URL(link.href).searchParams.get('mod')) === current?.id));
        }
    }
    if (which === 'users') await listUsers(wanted.get('user_q') || '');
    if (which === 'events') {
        await window.CMSEvents.show(
            wanted.get('event_q') || '', wanted.get('scope') || 'upcoming', Number(wanted.get('event')));
    }
}
function tab(which) {
    if (!canLeave()) return;
    go({tab: which === 'mods' ? '' : which, event: ''});
    showAddress();
}
for (const name of tabs) $('tab-' + name).addEventListener('click', () => tab(name));
function search() {
    go({q: $('cms-search').value.trim()});
    list();
}
$('cms-search-button').addEventListener('click', search);
$('cms-search').addEventListener('keydown', e => {
    if (e.key === 'Enter') {
        e.preventDefault();
        search();
    }
});
$('cms-more').addEventListener('click', () => list(true));
window.addEventListener('popstate', () => {
    if (canLeave()) showAddress();
    else history.pushState(null, '', shownAddress);
});
// After cms-events.js, which the calendar tab needs.
window.addEventListener('DOMContentLoaded', async () => {
    try {
        await loadCategories();
        await showAddress();
    } catch (e) {
        status(e.message, true);
    }
});
