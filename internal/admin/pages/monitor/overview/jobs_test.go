package overview

import (
	"testing"
)

func TestJobHelp_KnowsEveryJobTheServerRegisters(t *testing.T) {
	for _, n := range []string{"catalog sync", "detail warmup", "image cache", "quiz silhouettes", "daily cleanup", "push random-pokemon-dev"} {
		if h := jobHelp(n); h == "Background task." {
			t.Errorf("no description for %q", n)
		}
	}
	if jobHelp("mystery") != "Background task." {
		t.Error("no fallback description")
	}
}
