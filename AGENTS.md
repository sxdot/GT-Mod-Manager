# GT Mod Manager

Develop in the laptop checkout, ~/Projects/GT-Mod-Manager/source on main, whose origin is https://github.com/sxdot/GT-Mod-Manager. Push every commit to GitHub as it is made. The VPS (ssh oracle-vps, passwordless sudo) holds no Git checkout: it runs only the deployed server binary. Review git status and DEVELOPMENT_STATUS.md at the start of each session. Preserve pre-existing edits and tests. Keep production SQLite, credentials, runtime configuration, and user files outside Git.

Use the Go server, SQLite, and embedded web frontend; templates and static files are compiled into the binary, so the binary is the whole deployment. Run server checks and builds on the laptop in the podman container, at most 4 jobs, through ../build/cache/dev-build.sh:

    gofmt -l server/
    go test -p 1 -count=1 ./server/...
    go vet ./server/...
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/gtmodrepo ./server/cmd/gtmodrepo

Build releases from a clean tree containing only the work being deployed. To deploy, copy the binary to the VPS, back up /usr/local/bin/gtmodrepo and /etc/gt-mod-repo/config.env under /var/backups, install the new binary as root with mode 0755, restart gt-mod-repo.service, and check health and the journal.

Use temporary SQLite and storage for upload tests. Keep archives streamed to disk. Preserve pending moderation for new uploads, except from trusted users (the Users tab of the CMS, `users.trusted`), and validate archives before storage. Maintain DEVELOPMENT_STATUS.md and commit and push tested work. For test builds, always build through GitHub Actions, download the resulting artifact, and test that downloaded artifact. Do not substitute a locally built package. Actions is enabled; older documentation saying otherwise is stale.

Obtain approval for destructive operations and consequential production changes. Back up SQLite before schema migrations. The service is gt-mod-repo.service with its environment in /etc/gt-mod-repo/config.env. Its health endpoint is /api/v1/health. Limit production work to this project.
