# GT3 Revisited Web analytics deployment

Set `GT3_WEB_DIR=/srv/gt3web` on `gt-mod-repo.service`. The directory must contain the game
`index.html` and be readable by the service account. The setting is optional and disabled when
empty. No ISO is stored or accessed by the server.

Within the existing Caddy site, keep the `/gt3` redirect and use:

```caddyfile
redir /gt3 /gt3/ 308
handle /gt3/* {
    @gameDocument path /gt3/ /gt3/index.html
    handle @gameDocument {
        reverse_proxy 127.0.0.1:8090
    }
    handle {
        uri strip_prefix /gt3
        root * /srv/gt3web
        header Cross-Origin-Opener-Policy same-origin
        header Cross-Origin-Embedder-Policy require-corp
        file_server
    }
}
handle {
    reverse_proxy 127.0.0.1:8090
}
```

The game route sends isolation headers and `Cache-Control: no-store`. Successful GET document
requests count once through the existing recorder. HEAD, redirects, failed responses, and game
asset requests do not count as page views. `/gt3/index.html` redirects to `/gt3/`, preserving
query options. No JavaScript tracking beacon is needed, so direct links are tracked too.

The admin-only analytics panel shows selected-range human views for each site and combined
visitors, geography, browsers, devices and bot totals. It reuses the existing `page_views` path
column, requires no schema change, and does not backfill previously unrecorded visits.
