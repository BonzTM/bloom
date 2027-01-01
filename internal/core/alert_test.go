package core

import "testing"

func TestOP6AMessageLeavesOutANameWithAnAddressOrACredential(t *testing.T) {
	t.Parallel()
	for name, shown := range map[string]bool{
		"Films": true, "Radarr 4K": true, "Sonarr v4.0": true, "Jellyfin: living room": true, "Séries à voir": true,
		"http://films": false, "10.0.0.7": false, "films:7878": false, "radarr.example.test": false, "fd00::12": false,
		"reader@example": false, "key 0123456789abcdef0123456789abcdef": false,
	} {
		if got := (Alert{Name: name}).MessageName(); (got == name) != shown || (!shown && got != "") {
			t.Errorf("MessageName(%q) = %q, want it shown: %t", name, got, shown)
		}
	}
}
