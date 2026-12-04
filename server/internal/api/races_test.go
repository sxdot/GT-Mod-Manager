package api

import "testing"

func TestValidDiscordName(t *testing.T) {
	for name, want := range map[string]bool{
		"sxdot": true, "Speedy Racer": true, "racer_99.gt": true,
		"a": false, "everyone": false, "<@123>": false, "name#1234": false,
		"bad\nname": false, "averyveryveryverylongdiscordname1": false,
	} {
		if got := ValidDiscordName(name); got != want {
			t.Errorf("ValidDiscordName(%q) = %v, want %v", name, got, want)
		}
	}
}
