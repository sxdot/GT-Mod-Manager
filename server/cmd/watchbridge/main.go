// Command watchbridge is the game in a browser's way to the relay server without the site around it (internal/watch/raw.go):
//
//	watchbridge -relay 127.0.0.1:47631 -listen 127.0.0.1:8081 -origins localhost:8080
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"gtmodmanager/server/internal/watch"
)

func main() {
	relay := flag.String("relay", "127.0.0.1:47631", "the relay server, host:port")
	listen := flag.String("listen", "127.0.0.1:8081", "where the pages connect")
	origins := flag.String("origins", "localhost:8080", "the hosts whose pages may, separated by commas")
	flag.Parse()
	address := func(r *http.Request) string {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return r.RemoteAddr
		}
		return host
	}
	mux := http.NewServeMux()
	watch.NewHub(*relay, "", func() string { return "" }, address, watch.Names{}).RegisterRawRoutes(mux, strings.Split(*origins, ",")...)
	log.Printf("ws://%s/api/v1/watch/raw/<code> to %s", *listen, *relay)
	server := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.ListenAndServe())
}
