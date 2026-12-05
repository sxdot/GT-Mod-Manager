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
- Native Qt 6 desktop client

## Development Status

This project is currently under active development.

## Website

https://gtmods.privatedns.org

## Build

Requires Go.

    go test ./server/...
    go build -o bin/gtmodrepo ./server/cmd/gtmodrepo

## Desktop client

See [client/README.md](client/README.md) for build instructions and [Revisited mod compatibility](docs/revisited-compatibility.md) for the games' mod layouts.

## Support the project

If you find GT Mod Manager useful, you can support the project through Buy Me a Coffee. Contributions help cover hosting costs for the mod repository and support continued development of the desktop app and website.

[![Buy Me a Coffee](https://img.shields.io/badge/Buy_Me_a_Coffee-Support_the_project-FFDD00?style=for-the-badge&logo=buymeacoffee&logoColor=000000)](https://www.buymeacoffee.com/sxdot)

## License

GT Mod Manager is free software under the GNU Lesser General Public License, version 3 or (at your option) any later version. See [LICENSE](LICENSE); the LGPL builds on the GNU General Public License, version 3, in [COPYING](COPYING).

## Disclaimer

This is an unofficial community project and is not affiliated
with Sony Interactive Entertainment or Polyphony Digital.
