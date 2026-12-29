package main

import "math/rand/v2"

// brain is the map of the app that every simulator in a run shares. Controls
// are known by controller and name, not by state, so the same row is tried
// once however many states show it. The run's lock guards it.
type brain struct {
	known   map[string]map[string]bool   // controller -> controls seen there
	next    map[string]map[string]string // controller -> control -> controller it led to
	tried   map[string]bool              // control key; claimed when chosen
	avoid   map[string]bool              // led to a blocked screen, a crash or iOS prompts
	prompts map[string]int               // times an iOS prompt came up after it
	gone    map[string]int               // times it changed before the press, or opened a hidden alert
	sigs    map[string]bool
	keys    map[string]bool
}

func newBrain() *brain {
	return &brain{known: map[string]map[string]bool{}, next: map[string]map[string]string{},
		tried: map[string]bool{}, avoid: map[string]bool{}, gone: map[string]int{}, prompts: map[string]int{}, sigs: map[string]bool{}, keys: map[string]bool{}}
}

func controlKey(controller, name string) string { return controller + "\x00" + name }

func (b *brain) see(controller string, controls []*control) {
	k := b.known[controller]
	if k == nil {
		k = map[string]bool{}
		b.known[controller] = k
	}
	for _, c := range controls {
		k[c.Name] = true
	}
}

func (b *brain) led(from, name, to string) {
	if b.next[from] == nil {
		b.next[from] = map[string]string{}
	}
	b.next[from][name] = to
}

func (b *brain) untried(controller string) bool {
	for name := range b.known[controller] {
		if k := controlKey(controller, name); !b.tried[k] && !b.avoid[k] {
			return true
		}
	}
	return false
}

// frontier is how many presses each controller is from one that still has an
// untried control. It is empty when everything known has been tried.
func (b *brain) frontier() map[string]int {
	d := map[string]int{}
	for c := range b.known {
		if b.untried(c) {
			d[c] = 0
		}
	}
	for hop := 1; hop < 12; hop++ {
		var add []string
		for from, outs := range b.next {
			if _, ok := d[from]; ok {
				continue
			}
			for name, to := range outs {
				if _, ok := d[to]; ok && !b.avoid[controlKey(from, name)] {
					add = append(add, from)
					break
				}
			}
		}
		if len(add) == 0 {
			break
		}
		for _, c := range add {
			d[c] = hop
		}
	}
	return d
}

// policy is one simulator's memory of what it has already repeated.
type policy struct {
	rng  *rand.Rand
	uses map[string]int // state signature and control -> presses from there
}

func newPolicy(seed uint64, simulator int) *policy {
	return &policy{rng: rand.New(rand.NewPCG(seed, uint64(simulator))), uses: map[string]int{}}
}

// choose picks an untried control at random. With none left here, it picks the
// one most likely to lead to a screen that has some. nil means start over from
// the root.
func (p *policy) choose(b *brain, o *observation, controls []*control, justReset bool) (pick *control, fresh bool) {
	var untried, usable []*control
	for _, c := range controls {
		k := controlKey(o.Controller, c.Name)
		if b.avoid[k] {
			continue
		}
		usable = append(usable, c)
		if !b.tried[k] {
			untried = append(untried, c)
		}
	}
	if len(untried) > 0 {
		pick = untried[p.rng.IntN(len(untried))]
		b.tried[controlKey(o.Controller, pick.Name)] = true
	} else {
		far := b.frontier()
		best := 1e9
		for _, c := range usable {
			cost := 6.0 // leads somewhere unknown
			if to, ok := b.next[o.Controller][c.Name]; ok {
				if to == o.Controller {
					cost = 8
				} else if hops, ok := far[to]; ok {
					cost = float64(hops)
				}
			}
			cost += 4*float64(p.uses[o.Sig+"\x00"+c.Name]) + p.rng.Float64()*1.4
			if cost < best {
				best, pick = cost, c
			}
		}
		if best > 14 && !justReset {
			return nil, false
		}
	}
	if pick != nil {
		p.uses[o.Sig+"\x00"+pick.Name]++
	}
	return pick, len(untried) > 0
}
