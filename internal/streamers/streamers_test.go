package streamers

import (
	"regexp"
	"testing"
	"time"
)

func TestPartnerSnapshotAndPlatformIsolation(t *testing.T) {
	if _, err := time.Parse(time.RFC3339, FetchedAt); err != nil {
		t.Fatal(err)
	}
	if Source != "https://pokeidle.io/app" {
		t.Fatal("missing provenance")
	}
	valid := regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	for platform, count := range map[string]int{"twitch": 22, "kick": 24} {
		list := List(platform, "")
		if len(list) != count {
			t.Fatal("incomplete snapshot", platform, len(list))
		}
		seen := map[string]bool{}
		for _, entry := range list {
			if !valid.MatchString(entry.Login) || seen[entry.Login] || entry.Name == "" {
				t.Fatal("invalid partner", entry)
			}
			seen[entry.Login] = true
			for _, r := range entry.Name {
				if r < 32 || r == 127 {
					t.Fatal("control character in partner name")
				}
			}
		}
		list[0].Login = "mutated"
		if List(platform, "")[0].Login == "mutated" {
			t.Fatal("caller changed shared snapshot")
		}
	}
	for platform, want := range map[string]string{"twitch": "patopapao", "kick": "patopapao2"} {
		list := List(platform, " PATO ")
		if len(list) != 1 || list[0].Login != want {
			t.Fatal("platform search mixed", list)
		}
	}
	if len(List("unsupported", "")) != 0 || len(List("kick", "not-a-partner")) != 0 {
		t.Fatal("unexpected suggestions")
	}
}
