package database

import "testing"

func TestModMake(t *testing.T) {
	cases := map[string]string{
		"Audi Le Mans Quattro – R8 Blue (GT4 Rebadged)":       "audi",
		"AU Ford Falcon XR8 – Red (GT4 Rebadged)":             "ford",
		"NISMO R33 GT-R LM – (Blue) Livery (GT4 Rebadged)":    "nissan",
		"RE Amemiya RX-7 GT300 Race Car – Red (GT4 Rebadged)": "mazda",
		"RUF (All Cars) – (GT4 Rebadged)":                     "ruf",
		"Mercedes-McLaren West F1 Car (TEST)":                 "mercedes-benz",
		"Mclaren F1 GTR – Blue (GT4 Rebadged)":                "mclaren",
		"Corvette C8.R GT3 (GT4R)":                            "chevrolet",
		"Chevy NASCAR for GT3R Circa 07":                      "chevrolet",
		"Challenger Hellcat":                                  "dodge",
		"CLK GTR":                                             "mercedes-benz",
		"NASCAR Camry 2015":                                   "toyota",
		"HSV Maloo GTS":                                       "holden",
		"FPV FG Falcon Pursuit Ute":                           "ford",
		"Eunos Cosmo Type E CCS 1990":                         "mazda",
		"2019 Subaru WRX STI with Rowen mods":                 "subaru",
		"Porsche 911 RWB (993) 1995":                          "porsche",
		"Grand Canyon – (GT4 Rebadged)":                       "",
		"Wheels – (Black) (GT4 Rebadged)":                     "",
		"HP V8 IndyCar":                                       "",
	}
	for name, want := range cases {
		if got := ModMake(name); got != want {
			t.Errorf("ModMake(%q) = %q, want %q", name, got, want)
		}
	}
	if ModCollection("Grand Canyon – (GT4 Rebadged)") != RebadgedCollection || ModCollection("CLK GTR") != "" {
		t.Error("ModCollection mismatch")
	}
}
