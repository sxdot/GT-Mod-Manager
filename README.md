<p align="center">
  <img src="docs/images/banner.webp" alt="GT Mod Manager" width="100%">
</p>

<p align="center">
  <a href="https://github.com/sxdot/GT-Mod-Manager/releases/latest"><img src="https://img.shields.io/badge/release-v1.0rc1-1f5fbf?style=flat-square&labelColor=555" alt="release v1.0rc1"></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20Android-1f5fbf?style=flat-square&labelColor=555" alt="platforms">
  <img src="https://img.shields.io/badge/built%20with-Qt%206%20%7C%20Go-1f5fbf?style=flat-square&labelColor=555" alt="Qt 6 and Go">
  <img src="https://img.shields.io/badge/license-LGPL--3.0-1f5fbf?style=flat-square&labelColor=555" alt="license LGPL-3.0">
  <a href="https://www.gtmods.site"><img src="https://img.shields.io/badge/mods-www.gtmods.site-1f5fbf?style=flat-square&labelColor=555" alt="mod site"></a>
</p>
<p align="center">
  <a href="https://github.com/sxdot/GT3-revisited"><img src="https://img.shields.io/badge/for-GT3%20Revisited-c0182f?style=flat-square&labelColor=1a1f36" alt="for GT3 Revisited"></a>
  <a href="https://github.com/sxdot/GT4-revisited"><img src="https://img.shields.io/badge/for-GT4%20Revisited-c0182f?style=flat-square&labelColor=1a1f36" alt="for GT4 Revisited"></a>
</p>

<p align="center">
  <a href="https://discord.gg/FAaYMn8AFM"><img src="https://img.shields.io/badge/Discord-GT4%20SpecII%20Revisited%20%26%20GT%20Mod%20Manager-5865F2?style=for-the-badge&logo=discord&logoColor=white" alt="Discord" height="32"></a>
</p>

<p align="center">
  <a href="https://www.buymeacoffee.com/sxdot"><img src="https://www.gtmods.site/coffee.svg" alt="Buy me a coffee" height="50"></a>
  <a href="https://cash.app/$DylanHarkleroad4"><img src="https://img.shields.io/badge/Cash_App-$DylanHarkleroad4-00D64F?style=for-the-badge&logo=cashapp&logoColor=white" alt="Cash App" height="50"></a>
  <a href="https://venmo.com/u/DHarkleroad"><img src="https://img.shields.io/badge/Venmo-@DHarkleroad-008CFF?style=for-the-badge&logo=venmo&logoColor=white" alt="Venmo" height="50"></a>
</p>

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
- Linux and Windows desktop clients, and an Android app
- SHA-256 integrity verification
- Safe archive validation

## Technology

- Go backend
- SQLite database
- HTML, CSS and JavaScript web interface
- Caddy reverse proxy
- Native Qt 6 desktop client
- Hybrid cars: a new car from any car in the game with the engine, sound, drivetrain or tires of others (desktop)
- INI Editor for car files, including new cars from scratch (desktop)

## Development Status

This project is currently under active development.

## Website

https://www.gtmods.site

## Build

Requires Go.

    go test ./server/...
    go build -o bin/gtmodrepo ./server/cmd/gtmodrepo

## Desktop client

See [client/README.md](client/README.md) for build instructions and [Revisited mod compatibility](docs/revisited-compatibility.md) for the games' mod layouts.

## Support the project

If you find GT Mod Manager useful, you can support the project through Buy Me a Coffee, Cash App or Venmo. Contributions help cover hosting costs for the mod repository and support continued development of the desktop app and website.

[![Buy Me a Coffee](https://img.shields.io/badge/Buy_Me_a_Coffee-Support_the_project-FFDD00?style=for-the-badge&logo=buymeacoffee&logoColor=000000)](https://www.buymeacoffee.com/sxdot)
[![Cash App](https://img.shields.io/badge/Cash_App-$DylanHarkleroad4-00D64F?style=for-the-badge&logo=cashapp&logoColor=white)](https://cash.app/$DylanHarkleroad4)
[![Venmo](https://img.shields.io/badge/Venmo-@DHarkleroad-008CFF?style=for-the-badge&logo=venmo&logoColor=white)](https://venmo.com/u/DHarkleroad)

## License

GT Mod Manager is free software under the GNU Lesser General Public License, version 3 or (at your option) any later version. See [LICENSE](LICENSE); the LGPL builds on the GNU General Public License, version 3, in [COPYING](COPYING).

## Disclaimer

This is an unofficial community project and is not affiliated
with Sony Interactive Entertainment or Polyphony Digital.
