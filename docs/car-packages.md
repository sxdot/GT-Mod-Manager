# Car packages for online races

GT4 SpecII Revisited downloads the mod cars of a player's opponents from the website:
`GET /api/v1/car-packages/{sha256}`. A car package is one mod car's file and the pictures and bodies it names, in the game's own
layout (`server/internal/carpackage`). Its SHA-256 is the name under which players' games know the car.

The server looks into each approved `gt4r` archive once (new ones every two minutes, the first time all of them) and writes the
packages it finds to `car_packages`. Nothing is stored twice: a package is read out of its archive when asked for, also when that is in R2 (`docs/r2.md`). Private,
pending and rejected mods answer 404, and the game then gets the car from the player who drives it. So does a version of a car
that is not on the site.

The game has no TLS of its own and asks over plain HTTP; it accepts only bytes with the SHA-256 it asked for. Caddy must
therefore serve this one path on port 80 and go on redirecting the rest:

```caddyfile
http://gtmods.site {
	handle /api/v1/car-packages/* {
		reverse_proxy 127.0.0.1:8090
	}
	handle {
		redir https://{host}{uri} 308
	}
}
```
