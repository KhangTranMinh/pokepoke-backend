package pokeapi

// Map DTO -> model của mình, giống DtoMapper trong app. Hàm thuần, không I/O, nên test chỉ cần JSON mẫu ở testdata/.

import (
	"fmt"
	"net/url"
	"path"
	"sort"
	"strconv"
)

// IDFromURL extracts the numeric id from a PokeAPI resource URL
// ("https://pokeapi.co/api/v2/pokemon/25/" -> 25).
func IDFromURL(raw string) (int, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return 0, fmt.Errorf("parse resource url %q: %w", raw, err)
	}
	id, err := strconv.Atoi(path.Base(u.Path))
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("resource url %q does not end in a positive id", raw)
	}
	return id, nil
}

// MapDetail converts PokeAPI DTOs into the api.md §3.2 payload. It is pure: no
// I/O and no clock (FetchedAt stays zero for the caller to set).
func MapDetail(p Pokemon, chain EvolutionChain) (Detail, error) {
	root, err := mapChain(chain.Chain, false)
	if err != nil {
		return Detail{}, fmt.Errorf("map evolution chain %d: %w", chain.ID, err)
	}
	d := Detail{
		ID:               p.ID,
		Name:             p.Name,
		HeightDecimeters: p.Height,
		WeightHectograms: p.Weight,
		Types:            make([]string, 0, len(p.Types)),
		Abilities:        make([]DetailAbil, 0, len(p.Abilities)),
		Stats:            make([]DetailStat, 0, len(p.Stats)),
		EvolutionChain:   root,
	}
	if p.BaseExperience != nil {
		d.BaseExperience = *p.BaseExperience
	}

	types := append([]PokemonType(nil), p.Types...)
	sort.SliceStable(types, func(i, j int) bool { return types[i].Slot < types[j].Slot })
	for _, t := range types {
		d.Types = append(d.Types, t.Type.Name)
	}
	abilities := append([]Ability(nil), p.Abilities...)
	sort.SliceStable(abilities, func(i, j int) bool { return abilities[i].Slot < abilities[j].Slot })
	for _, a := range abilities {
		d.Abilities = append(d.Abilities, DetailAbil{Name: a.Ability.Name, IsHidden: a.IsHidden})
	}
	for _, s := range p.Stats {
		d.Stats = append(d.Stats, DetailStat{Name: s.Stat.Name, BaseValue: s.BaseStat})
	}
	return d, nil
}

// Đệ quy: chuỗi tiến hóa là một cây (Eevee có nhiều nhánh). Nút gốc không có điều kiện tiến hóa.
func mapChain(l ChainLink, withCondition bool) (EvolutionNode, error) {
	id, err := IDFromURL(l.Species.URL)
	if err != nil {
		return EvolutionNode{}, fmt.Errorf("species %q: %w", l.Species.Name, err)
	}
	n := EvolutionNode{
		Pokemon:   EvolutionPokemon{ID: id, Name: l.Species.Name},
		EvolvesTo: make([]EvolutionNode, 0, len(l.EvolvesTo)),
	}
	if withCondition && len(l.EvolutionDetails) > 0 {
		n.Condition = mapCondition(l.EvolutionDetails[0])
	}
	for _, c := range l.EvolvesTo {
		child, err := mapChain(c, true)
		if err != nil {
			return EvolutionNode{}, err
		}
		n.EvolvesTo = append(n.EvolvesTo, child)
	}
	return n, nil
}

func mapCondition(d EvolutionDetail) *Condition {
	c := &Condition{MinLevel: d.MinLevel}
	if d.Trigger != nil {
		c.Trigger = d.Trigger.Name
	}
	if d.Item != nil {
		name := d.Item.Name
		c.Item = &name
	}
	return c
}
