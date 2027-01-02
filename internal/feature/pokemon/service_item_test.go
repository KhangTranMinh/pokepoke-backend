package pokemon

import (
	"strings"
	"testing"
)

func TestAllImageURLsStartWithPublicBaseURL(t *testing.T) {
	e := syncedEnv(t)
	if _, err := e.db.Write.Exec(`UPDATE pokemon SET image_status='cached' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Write.Exec(`UPDATE pokemon SET image_status='missing' WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, it := range decodePage(t, get(e.handler(), "/v1/pokemon")).Items {
		urls = append(urls, it.ImageURL, it.ThumbnailURL)
	}
	v, _ := e.svc.Detail(t.Context(), 1)
	urls = append(urls, v.ImageURL, v.ThumbnailURL)
	var walk func(n Evolution)
	walk = func(n Evolution) {
		urls = append(urls, n.Pokemon.ImageURL, n.Pokemon.ThumbnailURL)
		for _, c := range n.EvolvesTo {
			walk(c)
		}
	}
	walk(v.EvolutionChain)
	for _, u := range urls {
		if !strings.HasPrefix(u, imgBase+"/") {
			t.Errorf("url %q does not start with %s/", u, imgBase)
		}
	}
	if urls[0] != imgBase+"/artwork/1.png" || urls[2] != imgBase+"/placeholder.png" {
		t.Errorf("unexpected urls: %v", urls[:4])
	}
}
