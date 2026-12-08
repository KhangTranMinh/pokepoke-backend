package pokeapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadFixture[T any](t *testing.T, name string) T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "pokeapi", name))
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return v
}

func mapFixture(t *testing.T, pokemon, chain string) Detail {
	t.Helper()
	d, err := MapDetail(loadFixture[Pokemon](t, pokemon), loadFixture[EvolutionChain](t, chain))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestMapDetail_BulbasaurAllFields(t *testing.T) {
	d := mapFixture(t, "pokemon_1.json", "evolution-chain_1.json")

	if d.ID != 1 || d.Name != "bulbasaur" || d.HeightDecimeters != 7 || d.WeightHectograms != 69 || d.BaseExperience != 64 {
		t.Errorf("scalars: %+v", d)
	}
	if got := strings.Join(d.Types, ","); got != "grass,poison" {
		t.Errorf("types = %s, want grass,poison (slot order)", got)
	}
	wantAbil := []DetailAbil{{"overgrow", false}, {"chlorophyll", true}}
	if len(d.Abilities) != 2 || d.Abilities[0] != wantAbil[0] || d.Abilities[1] != wantAbil[1] {
		t.Errorf("abilities = %+v, want %+v (hidden flagged)", d.Abilities, wantAbil)
	}
	wantStats := []DetailStat{{"hp", 45}, {"attack", 49}, {"defense", 49}, {"special-attack", 65}, {"special-defense", 65}, {"speed", 45}}
	if len(d.Stats) != len(wantStats) {
		t.Fatalf("stats = %+v", d.Stats)
	}
	for i, s := range wantStats {
		if d.Stats[i] != s {
			t.Errorf("stat %d = %+v, want %+v", i, d.Stats[i], s)
		}
	}

	root := d.EvolutionChain
	if root.Pokemon.ID != 1 || root.Pokemon.Name != "bulbasaur" || root.Condition != nil || len(root.EvolvesTo) != 1 {
		t.Fatalf("root = %+v", root)
	}
	ivy := root.EvolvesTo[0]
	if ivy.Pokemon.ID != 2 || ivy.Condition == nil || ivy.Condition.Trigger != "level-up" ||
		ivy.Condition.MinLevel == nil || *ivy.Condition.MinLevel != 16 || ivy.Condition.Item != nil {
		t.Errorf("ivysaur = %+v cond=%+v", ivy, ivy.Condition)
	}
	venu := ivy.EvolvesTo[0]
	if venu.Pokemon.ID != 3 || venu.Condition == nil || *venu.Condition.MinLevel != 32 || len(venu.EvolvesTo) != 0 {
		t.Errorf("venusaur = %+v", venu)
	}
}

func TestMapDetail_EeveeMultiBranchTree(t *testing.T) {
	d := mapFixture(t, "pokemon_133.json", "evolution-chain_67.json")
	root := d.EvolutionChain
	if root.Pokemon.Name != "eevee" || root.Condition != nil {
		t.Fatalf("root = %+v", root)
	}
	if len(root.EvolvesTo) != 8 {
		t.Fatalf("eevee branches = %d, want 8", len(root.EvolvesTo))
	}
	byName := map[string]EvolutionNode{}
	for _, n := range root.EvolvesTo {
		byName[n.Pokemon.Name] = n
		if len(n.EvolvesTo) != 0 {
			t.Errorf("%s should be a leaf", n.Pokemon.Name)
		}
		if n.Condition == nil || n.Condition.Trigger == "" {
			t.Errorf("%s has no condition", n.Pokemon.Name)
		}
	}
	vap := byName["vaporeon"]
	if vap.Pokemon.ID != 134 || vap.Condition.Trigger != "use-item" || vap.Condition.Item == nil || *vap.Condition.Item != "water-stone" || vap.Condition.MinLevel != nil {
		t.Errorf("vaporeon = %+v cond=%+v", vap, vap.Condition)
	}
	for _, name := range []string{"jolteon", "flareon", "espeon", "umbreon", "leafeon", "glaceon", "sylveon"} {
		if _, ok := byName[name]; !ok {
			t.Errorf("missing branch %s", name)
		}
	}
	// Eevee has a hidden ability.
	hidden := 0
	for _, a := range d.Abilities {
		if a.IsHidden {
			hidden++
		}
	}
	if hidden != 1 {
		t.Errorf("hidden abilities = %d, want 1: %+v", hidden, d.Abilities)
	}
}

func TestMapDetail_NoEvolution(t *testing.T) {
	d := mapFixture(t, "pokemon_128.json", "evolution-chain_63.json")
	if d.EvolutionChain.Pokemon.Name != "tauros" || d.EvolutionChain.Condition != nil || d.EvolutionChain.EvolvesTo == nil || len(d.EvolutionChain.EvolvesTo) != 0 {
		t.Errorf("chain = %+v", d.EvolutionChain)
	}
	raw, err := json.Marshal(d.EvolutionChain)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"pokemon":{"id":128,"name":"tauros"},"condition":null,"evolvesTo":[]}`; string(raw) != want {
		t.Errorf("json = %s, want %s", raw, want)
	}
}

func TestMapDetail_AlternateFormKeepsFormIDAndSpeciesChain(t *testing.T) {
	d := mapFixture(t, "pokemon_10001.json", "evolution-chain_202.json")
	if d.ID != 10001 || d.Name != "deoxys-attack" {
		t.Errorf("id/name = %d %s", d.ID, d.Name)
	}
	if d.EvolutionChain.Pokemon.ID != 386 {
		t.Errorf("chain root = %+v, want species id 386", d.EvolutionChain.Pokemon)
	}
}

func TestMapDetail_OrdersBySlotAndHandlesMissingData(t *testing.T) {
	p := Pokemon{
		ID: 9, Name: "x",
		Types:     []PokemonType{{Slot: 2, Type: NamedRef{Name: "poison"}}, {Slot: 1, Type: NamedRef{Name: "grass"}}},
		Abilities: []Ability{{Slot: 3, IsHidden: true, Ability: NamedRef{Name: "h"}}, {Slot: 1, Ability: NamedRef{Name: "a"}}},
	}
	chain := EvolutionChain{ID: 5, Chain: ChainLink{
		Species: NamedRef{Name: "x", URL: "https://pokeapi.co/api/v2/pokemon-species/9/"},
		EvolvesTo: []ChainLink{{
			Species:          NamedRef{Name: "y", URL: "https://pokeapi.co/api/v2/pokemon-species/10/"},
			EvolutionDetails: nil, // empty evolution_details on a non-root node
		}},
	}}
	d, err := MapDetail(p, chain)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.Types, ",") != "grass,poison" {
		t.Errorf("types = %v", d.Types)
	}
	if d.Abilities[0].Name != "a" || !d.Abilities[1].IsHidden {
		t.Errorf("abilities = %+v", d.Abilities)
	}
	if d.BaseExperience != 0 {
		t.Errorf("baseExperience = %d, want 0 for null", d.BaseExperience)
	}
	if got := d.EvolutionChain.EvolvesTo[0]; got.Condition != nil || got.Pokemon.ID != 10 {
		t.Errorf("child = %+v", got)
	}
	// Trigger-less detail still maps (empty trigger), item stays nil.
	c := mapCondition(EvolutionDetail{})
	if c.Trigger != "" || c.Item != nil || c.MinLevel != nil {
		t.Errorf("cond = %+v", c)
	}
}

func TestMapDetail_BadSpeciesURLFails(t *testing.T) {
	chain := EvolutionChain{ID: 1, Chain: ChainLink{Species: NamedRef{Name: "x", URL: "https://pokeapi.co/api/v2/pokemon-species/"}}}
	if _, err := MapDetail(Pokemon{}, chain); err == nil {
		t.Fatal("expected error")
	}
	chain.Chain.Species.URL = "https://pokeapi.co/api/v2/pokemon-species/1/"
	chain.Chain.EvolvesTo = []ChainLink{{Species: NamedRef{Name: "y", URL: "%zz"}}}
	if _, err := MapDetail(Pokemon{}, chain); err == nil {
		t.Fatal("expected error for child")
	}
}

func TestIDFromURL(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"https://pokeapi.co/api/v2/pokemon/25/", 25, false},
		{"https://pokeapi.co/api/v2/pokemon/10001", 10001, false},
		{"https://pokeapi.co/api/v2/pokemon/", 0, true},
		{"https://pokeapi.co/api/v2/pokemon/0/", 0, true},
		{"%zz", 0, true},
	}
	for _, tt := range tests {
		got, err := IDFromURL(tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("IDFromURL(%q) = %d, %v", tt.in, got, err)
		}
	}
}
