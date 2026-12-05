package analytics

import "strings"

type Agent struct {
	Browser, OS, Device string
	Bot                 bool
}

var botMarkers = []string{"bot", "crawl", "spider", "slurp", "curl/", "wget/",
	"python-", "go-http-client", "headless", "facebookexternalhit", "preview",
	"httpclient", "okhttp", "java/", "libwww", "scrapy", "monitor", "uptime"}

// ParseUserAgent classifies a User-Agent header into coarse browser, OS and
// device buckets. Brave and some Chromium forks report themselves as Chrome.
func ParseUserAgent(ua string) Agent {
	lower := strings.ToLower(ua)
	a := Agent{Browser: "Other", OS: "Other", Device: "Desktop"}
	if strings.TrimSpace(ua) == "" {
		return Agent{Browser: "Unknown", OS: "Unknown", Device: "Bot", Bot: true}
	}
	for _, marker := range botMarkers {
		if strings.Contains(lower, marker) {
			a.Bot = true
			a.Device = "Bot"
			a.Browser = "Bot / script"
			break
		}
	}

	switch {
	case strings.Contains(ua, "Windows"):
		a.OS = "Windows"
	case strings.Contains(ua, "Android"):
		a.OS = "Android"
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"), strings.Contains(ua, "iPod"):
		a.OS = "iOS"
	case strings.Contains(ua, "CrOS"):
		a.OS = "ChromeOS"
	case strings.Contains(ua, "Macintosh"), strings.Contains(ua, "Mac OS X"):
		a.OS = "macOS"
	case strings.Contains(ua, "Linux"), strings.Contains(ua, "X11"):
		a.OS = "Linux"
	}

	if a.Bot {
		return a
	}

	switch {
	case strings.Contains(ua, "Edg/"), strings.Contains(ua, "EdgA/"), strings.Contains(ua, "EdgiOS/"):
		a.Browser = "Edge"
	case strings.Contains(ua, "OPR/"), strings.Contains(ua, "Opera"):
		a.Browser = "Opera"
	case strings.Contains(ua, "Vivaldi/"):
		a.Browser = "Vivaldi"
	case strings.Contains(ua, "SamsungBrowser/"):
		a.Browser = "Samsung Internet"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS/"):
		a.Browser = "Firefox"
	case strings.Contains(ua, "CriOS/"), strings.Contains(ua, "Chrome/"), strings.Contains(ua, "Chromium/"):
		a.Browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		a.Browser = "Safari"
	}

	switch {
	case strings.Contains(ua, "iPad"), a.OS == "Android" && !strings.Contains(ua, "Mobile"):
		a.Device = "Tablet"
	case strings.Contains(ua, "Mobi"), strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPod"):
		a.Device = "Mobile"
	}
	return a
}
