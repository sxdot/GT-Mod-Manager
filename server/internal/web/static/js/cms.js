'use strict';
const $ = id => document.getElementById(id);
let categories = [], current = null, dirty = false, next = 0, loading = false;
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
        if (!append) $('cms-list').replaceChildren();
        for (const m of result.mods) {
            const b = node('button');
            b.className = 'cms-card';
            b.type = 'button';
            b.setAttribute('aria-current', String(current?.id === m.id));
            b.append(
                node('strong', m.name),
                node('small', `${m.game} · ${m.status}${m.hidden ? ' · Private' : ''}`));
            b.addEventListener('click', () => {
                if (discard()) openMod(m.id);
            });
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
async function history(entity, key, target) {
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
        history('mod', id, $('cms-history'));
        status('Loaded saved details.');
    } catch (e) {
        status(e.message, true);
    }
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
        current = null;
        dirty = false;
        form.hidden = true;
        $('editor-empty').hidden = false;
        $('editor-empty').textContent = 'Mod deleted. Choose another mod to edit.';
        await history('mod', id, $('cms-history'));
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
        h.addEventListener('click', () => history('category', c.slug, $('category-history')));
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
function tab(which) {
    if (!discard()) return;
    if (which !== 'events' && window.CMSEvents && !window.CMSEvents.canLeave()) return;
    dirty = false;
    for (const name of ['mods', 'categories', 'events']) {
        $(name + '-panel').hidden = which !== name;
        $('tab-' + name).setAttribute('aria-pressed', String(which === name));
    }
    if (which === 'mods' && current) openMod(current.id);
    if (which === 'events') window.CMSEvents?.enter();
}
$('tab-mods').addEventListener('click', () => tab('mods'));
$('tab-categories').addEventListener('click', () => tab('categories'));
$('tab-events').addEventListener('click', () => tab('events'));
$('cms-search-button').addEventListener('click', () => list());
$('cms-search').addEventListener('keydown', e => {
    if (e.key === 'Enter') {
        e.preventDefault();
        list();
    }
});
$('cms-more').addEventListener('click', () => list(true));
(async () => {
    try {
        await loadCategories();
        await list();
    } catch (e) {
        status(e.message, true);
    }
})();
