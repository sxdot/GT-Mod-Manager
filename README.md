# GT Mod Manager

A community modification repository and desktop mod manager for
GT3-Revisited and GT4-Revisited.

## Project Goals

- Centralized community mod repository
- GT3-Revisited and GT4-Revisited support
- Contributor accounts and mod submissions
- Administrator moderation and approval
- Mod version management
- Automatic installation and updates
- Linux and Windows desktop clients
- SHA-256 integrity verification
- Safe archive validation

## Technology

- Go backend
- SQLite database
- HTML, CSS and JavaScript web interface
- Caddy reverse proxy
- Planned Qt 6 desktop client

## Development Status

This project is currently under active development.

## Website

https://gtmods.privatedns.org

## Build

Requires Go.

    go test ./server/...
    go build -o bin/gtmodrepo ./server/cmd/gtmodrepo

## Disclaimer

This is an unofficial community project and is not affiliated
with Sony Interactive Entertainment or Polyphony Digital.
