package sites

import (
	"testing"
)

func TestRemovedSitesAreNotOffered(t *testing.T) {
	config := LoadSitesConfig()
	if len(config.Sites) == 0 {
		t.Fatal("site configuration is empty")
	}
	removed := map[string]bool{
		"cfotz": true,
		"ilium": true,
		"iluim": true,
		"orv":   true,
		"pmuig": true,
	}
	for _, site := range config.Sites {
		if removed[site.Name] {
			t.Errorf("removed site %q remains in configuration", site.Name)
		}
	}
}
