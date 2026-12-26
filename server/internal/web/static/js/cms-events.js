'use strict';
(() => {
    const form = $('event-form');
    let selected = null, changed = false, next = 0, listRequest = 0, detailRequest = 0,
        notificationEvent = 0;
    function discard() {
        return !changed || confirm('Discard your unsaved event changes?');
    }
    function dirty() {
        changed = true;
        status('Unsaved event changes.');
    }
    form.addEventListener('input', dirty);
    form.addEventListener('change', dirty);
    function preview() {
        const value = form.elements.starts_at.value;
        $('event-time-preview').textContent = value ?
            `${value.replace('T', ' ')} in ${
                form.elements.timezone.value || 'the chosen time zone'}.` :
            '';
    }
    form.elements.starts_at.addEventListener('input', preview);
    form.elements.timezone.addEventListener('input', preview);
    const zones = new Set(['UTC', 'America/New_York', 'Europe/London', 'Australia/Sydney']);
    try {
        for (const zone of Intl.supportedValuesOf('timeZone')) zones.add(zone);
    } catch {
    }
    for (const zone of [...zones].sort()) {
        const option = node('option');
        option.value = zone;
        $('event-timezones').append(option);
    }
    function render(e) {
        selected = e;
        form.hidden = false;
        $('event-empty').hidden = true;
        $('event-heading').textContent = e.id ? e.title : 'Add calendar event';
        $('event-meta').textContent = e.id ?
            `Event #${e.id} · ${e.signups} driver${e.signups === 1 ? '' : 's'} signed up · ${
                new Date(e.starts_at * 1000).toLocaleString()}` :
            'A new event will appear in the public race calendar.';
        for (const name of ['title', 'game', 'description', 'organizer', 'timezone', 'capacity'])
            form.elements[name].value = e[name];
        form.elements.starts_at.value = e.local_time || '';
        $('save-event').textContent = e.id ? 'Save event' : 'Create event';
        $('delete-event').hidden = !e.id;
        $('reload-event').hidden = !e.id;
        $('event-history-panel').hidden = !e.id;
        changed = false;
        preview();
        if (e.id) {
            changeHistory('event', e.id, $('event-history'));
            notificationEvent = e.id;
            notifications(e.id);
        }
    }
    async function open(id) {
        const request = ++detailRequest;
        try {
            status('Loading event…');
            const e = await api('/api/v1/admin/events/' + id);
            if (request !== detailRequest) return;
            render(e);
            status('Loaded saved event.');
        } catch (error) {
            if (request === detailRequest) status(error.message, true);
        }
    }
    async function list(append = false) {
        const request = ++listRequest;
        $('event-search-button').disabled = true;
        try {
            const result = await api('/api/v1/admin/events?' + new URLSearchParams({
                                         q: $('event-search').value,
                                         scope: $('event-scope').value,
                                         before: append ? next : 0
                                     }));
            if (request !== listRequest) return;
            if (!append) $('event-list').replaceChildren();
            for (const e of result.events) {
                const b = card({tab: 'events', mod: '', event: e.id}, selected?.id === e.id, () => {
                    if (!discard()) return;
                    go({event: e.id});
                    markCard($('event-list'), b);
                    open(e.id);
                });
                b.append(
                    node('strong', e.title),
                    node(
                        'small',
                        `${e.local_time.replace('T', ' ')} · ${e.timezone} · ${
                            e.signups} signups`));
                $('event-list').append(b);
            }
            next = result.next;
            $('event-more').hidden = !next;
            if (!result.events.length && !append)
                $('event-list').append(node('p', 'No matching calendar events.'));
        } catch (error) {
            if (request === listRequest) status(error.message, true);
        } finally {
            if (request === listRequest) $('event-search-button').disabled = false;
        }
    }
    function search() {
        go({
            event_q: $('event-search').value.trim(),
            scope: $('event-scope').value === 'upcoming' ? '' : $('event-scope').value
        });
        list();
    }
    $('new-event').addEventListener('click', () => {
        if (!discard()) return;
        go({event: ''});
        markCard($('event-list'), null);
        ++detailRequest;
        const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
        render({
            id: 0,
            title: '',
            description: '',
            organizer: '',
            game: 'gt3r',
            timezone: zone,
            capacity: 0
        });
        status('Fill in the event, then choose Create event.');
        form.elements.title.focus();
    });
    form.addEventListener('submit', async event => {
        event.preventDefault();
        if (!selected) return;
        const payload = Object.fromEntries([
            'title', 'game', 'description', 'organizer', 'timezone', 'starts_at'
        ].map(name => [name, form.elements[name].value]));
        payload.capacity = Number(form.elements.capacity.value);
        payload.revision = selected.revision || '';
        const main = document.querySelector('main.cms');
        main.inert = true;
        status('Saving event…');
        try {
            const e = await api(
                '/api/v1/admin/events' + (selected.id ? '/' + selected.id : ''),
                selected.id ? 'PUT' : 'POST', payload);
            render(e);
            go({event: e.id}, true);
            await list();
            status(
                'Saved. The calendar is updated.' +
                (e.discord_queued ? ' Discord update queued.' : ''));
        } catch (error) {
            status(error.message, true);
        } finally {
            main.inert = false;
        }
    });
    $('reload-event').addEventListener('click', () => {
        if (selected?.id && discard()) open(selected.id);
    });
    $('delete-event').addEventListener('click', async () => {
        if (!selected?.id) return;
        if (!confirm(`Delete “${selected.title}” and its ${
                selected
                    .signups} signup(s)? This cannot be undone. The deletion is recorded in CMS history.`))
            return;
        const id = selected.id, main = document.querySelector('main.cms');
        main.inert = true;
        status('Deleting event…');
        try {
            const result =
                await api('/api/v1/admin/events/' + id, 'DELETE', {revision: selected.revision});
            selected = null;
            changed = false;
            ++detailRequest;
            go({event: ''}, true);
            form.hidden = true;
            $('event-empty').hidden = false;
            $('event-empty').textContent = 'Event deleted. Choose another event or add one.';
            $('event-history-panel').hidden = false;
            await changeHistory('event', id, $('event-history'));
            notificationEvent = id;
            notifications(id);
            await list();
            status('Event deleted. The calendar is updated.');
        } catch (error) {
            status(error.message, true);
        } finally {
            main.inert = false;
        }
    });
    $('event-search-button').addEventListener('click', search);
    $('event-search').addEventListener('keydown', e => {
        if (e.key === 'Enter') {
            e.preventDefault();
            search();
        }
    });
    $('event-scope').addEventListener('change', search);
    $('event-more').addEventListener('click', () => list(true));
    async function notifications(id) {
        try {
            const data = await api('/api/v1/admin/event-notifications?event_id=' + id);
            if (id !== notificationEvent) return;
            const box = $('event-notifications');
            box.replaceChildren();
            if (!data.enabled) box.append(node('p', 'Discord announcements are not configured.'));
            if (!data.jobs.length && data.enabled)
                box.append(node('p', 'No bot updates have been queued for this event yet.'));
            for (const job of data.jobs) {
                const row = node('div');
                row.append(node('p', `${job.kind}: ${job.status} · ${job.created_at} UTC`));
                if (job.error) row.append(node('pre', job.error));
                if (data.enabled && (job.status === 'failed' || job.status === 'retrying')) {
                    const retry = node('button', 'Retry Discord delivery');
                    retry.type = 'button';
                    retry.addEventListener('click', async () => {
                        retry.disabled = true;
                        try {
                            await api(
                                '/api/v1/admin/event-notifications/' + job.id + '/retry', 'POST',
                                {});
                            notifications(id);
                        } catch (error) {
                            status(error.message, true);
                            retry.disabled = false;
                        }
                    });
                    row.append(retry);
                }
                box.append(row);
            }
        } catch (error) {
            status(error.message, true);
        }
    }
    setInterval(() => {
        if (notificationEvent && !document.hidden && !$('events-panel').hidden)
            notifications(notificationEvent);
    }, 5000);
    window.CMSEvents = {
        dirty: () => changed,
        show: async (query, scope, id) => {
            $('event-search').value = query;
            $('event-scope').value = scope;
            if (id) await open(id);
            await list();
        },
        canLeave: () => {
            if (!discard()) return false;
            changed = false;
            if (selected) {
                selected = null;
                form.hidden = true;
                $('event-empty').hidden = false;
            }
            return true;
        }
    };
})();
