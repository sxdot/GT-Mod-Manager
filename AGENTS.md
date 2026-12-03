# GT Mod Manager

Develop through SSH on oracle-vps. The source checkout is /opt/gt-mod-manager on main. Review git status and DEVELOPMENT_STATUS.md at the start of each session. Preserve pre-existing edits and tests. Keep production SQLite, credentials, runtime configuration, and user files outside Git.

Use the Go server, SQLite, and embedded web frontend. The VPS has about 1 GiB of RAM. Run the server checks sequentially from the remote source checkout. Build and exercise Qt previews on the laptop rather than compiling Qt on the VPS.

    gofmt -w server/
    GOMAXPROCS=2 go test -p 1 -count=1 ./server/...
    GOMAXPROCS=2 go vet ./server/...
    GOMAXPROCS=2 go build -p 1 -trimpath -o bin/gtmodrepo ./server/cmd/gtmodrepo

Use temporary SQLite and storage for upload tests. Keep archives streamed to disk. Preserve pending moderation for new uploads and validate archives before storage. Maintain DEVELOPMENT_STATUS.md and commit and push tested work. The owner uses local build and test workflows, with GitHub Actions disabled for the repository.

Obtain approval for destructive operations and consequential production changes. Back up SQLite before schema migrations. The service is gt-mod-repo.service with its environment in /etc/gt-mod-repo/config.env. Its health endpoint is /api/v1/health. Limit production work to this project.
