package web

import (
	"fmt"
	"strings"

	"github.com/tombino104/skillvault/internal/store"
)

// La vista a grafo è un albero da sinistra a destra: categoria → agente → skill.
// Si disegna sul server, così ogni nodo è un link normale e «indietro» funziona.

const (
	nodeW, nodeH = 210, 34
	rowH, colW   = 46, 280
	margin       = 16
	head         = 24 // riga con i titoli delle colonne
)

type node struct {
	X, Y                   int
	Kind, Label, Sub, Full string
	URL                    string
	Color                  int
	Empty                  bool // agente senza skill
}

type edge struct {
	D     string
	Color int
	Copy  bool // collega due copie della stessa skill
}

type column struct {
	X     int
	Title string
}

type graph struct {
	W, H  int
	Cols  []column
	Nodes []node
	Edges []edge
}

func short(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// link unisce il bordo destro di un nodo al bordo sinistro di un altro.
func link(a, b node) edge {
	x1, y1, x2, y2 := a.X+nodeW, a.Y+nodeH/2, b.X, b.Y+nodeH/2
	m := (x1 + x2) / 2
	return edge{D: fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, m, y1, m, y2, x2, y2), Color: a.Color}
}

// drawGraph dispone quello che i filtri mostrano: tutto, una categoria o un agente.
func drawGraph(p page, skills []store.Skill) *graph {
	g := &graph{}
	byGroup := map[int64][]store.Skill{}
	for _, k := range skills {
		byGroup[k.GroupID] = append(byGroup[k.GroupID], k)
	}
	depth, y := 2, margin+head // colonne: 0 categoria, 1 agente, 2 skill
	if p.Agent != nil {
		depth = 1
	}
	x := func(col int) int { return margin + (col-(2-depth))*colW }
	for i, t := range []string{"Categorie", "Agenti", "Skill"}[2-depth:] {
		g.Cols = append(g.Cols, column{margin + i*colW, t})
	}
	add := func(n node) node {
		g.Nodes = append(g.Nodes, n)
		g.W = max(g.W, n.X+nodeW+margin+40)
		g.H = max(g.H, n.Y+nodeH+margin)
		return n
	}
	copies := map[string][]node{}
	for i, f := range p.Folders {
		if p.Filter.Category > 0 && f.ID != p.Filter.Category {
			continue
		}
		color := i % 6
		if f.ID == 0 {
			color = 6
		}
		var agents []node
		for _, a := range f.Agents {
			if p.Agent != nil && a.ID != p.Agent.ID {
				continue
			}
			top := y
			var leaves []node
			for _, k := range byGroup[a.ID] {
				n := add(node{X: x(2), Y: y, Kind: "skill", Label: short(k.Name, 22), Sub: fmt.Sprintf("v%d", k.ActiveNumber),
					Full: k.Name, URL: skillURL(k.ID), Color: color})
				leaves = append(leaves, n)
				key := strings.ToLower(k.Name)
				copies[key] = append(copies[key], n)
				y += rowH
			}
			if len(leaves) == 0 {
				y += rowH
			}
			sum := fmt.Sprintf("%d skill", len(leaves))
			if len(leaves) == 0 {
				sum = "vuoto"
			}
			an := add(node{X: x(1), Y: (top + y - rowH) / 2, Kind: "agent", Label: short(a.Name, 20), Full: a.Name, Sub: sum, Empty: len(leaves) == 0,
				URL: p.URL("g", a.ID, "c", 0, "s", ""), Color: color})
			for _, l := range leaves {
				g.Edges = append(g.Edges, link(an, l))
			}
			agents = append(agents, an)
		}
		if len(agents) == 0 {
			continue
		}
		if depth == 2 {
			cn := add(node{X: x(0), Y: (agents[0].Y + agents[len(agents)-1].Y) / 2, Kind: "category",
				Label: short(f.Name, 24), Full: f.Name, URL: p.URL("c", f.ID, "g", 0), Color: color})
			for _, a := range agents {
				g.Edges = append(g.Edges, link(cn, a))
			}
		}
		y += rowH / 2
	}
	for _, list := range copies {
		for i := 1; i < len(list); i++ {
			a, b := list[i-1], list[i]
			xr, y1, y2 := a.X+nodeW, a.Y+nodeH/2, b.Y+nodeH/2
			g.Edges = append(g.Edges, edge{D: fmt.Sprintf("M%d %d C%d %d %d %d %d %d", xr, y1, xr+40, y1, xr+40, y2, xr, y2), Color: a.Color, Copy: true})
		}
	}
	return g
}
