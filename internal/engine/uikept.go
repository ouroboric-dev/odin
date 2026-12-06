package engine

import (
	"cmp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/views"
)

// compareEarlier is what the design u keeps and changes of the earlier designs the run read, from the run's kept
// copy: its components and screens that the product has, each in the design's order, with the folder of the earlier
// design. It is nil when the run read no earlier design, and for a blocked design, which designs nothing: then
// nothing is said of earlier designs anywhere.
func compareEarlier(r *run.Run, u schema.UI) (*views.Comparison, error) {
	e, err := loadEarlierUI(r)
	if err != nil || e == nil || len(e.Publications) == 0 || u.Blocked != nil {
		return nil, err
	}
	c := &views.Comparison{}
	for _, now := range u.Components {
		i := slices.IndexFunc(e.Components, func(was earlierComponent) bool { return was.Name == now.Name })
		switch {
		case i < 0: // a new component
		case sameRecipe(e.Components[i].Recipe, now):
			c.Unchanged = append(c.Unchanged, views.Earlier{Name: now.Name, From: e.Components[i].From})
		default:
			c.Changed = append(c.Changed, views.Earlier{Name: now.Name, From: e.Components[i].From})
		}
	}
	for _, s := range u.Screens {
		if i := slices.IndexFunc(e.Screens, func(was earlierScreen) bool { return was.ID == s.ID }); i >= 0 {
			c.Replaced = append(c.Replaced, views.Earlier{Name: s.ID, From: e.Screens[i].From})
		}
	}
	return c, nil
}

// sameRecipe reports whether two recipes build the same component: the same rules, one for each part and state, each
// with the same tokens for each property, in their order, and the same layout. Not part of the recipe: the words of
// its purpose, and the order in which rules and properties are written (a property written twice keeps its order).
func sameRecipe(a, b schema.Recipe) bool {
	return slices.EqualFunc(rules(a), rules(b), func(x, y schema.RecipePart) bool {
		return x.Part == y.Part && x.State == y.State && slices.Equal(x.Layout, y.Layout) &&
			slices.EqualFunc(x.Tokens, y.Tokens, func(s, t schema.TokenStyle) bool {
				return s.Property == t.Property && slices.Equal(s.Tokens, t.Tokens)
			})
	})
}

// rules are the rules of c by part and state, each with its tokens and its layout by property. c is not changed.
func rules(c schema.Recipe) []schema.RecipePart {
	out := slices.Clone(c.Parts)
	for i := range out {
		out[i].Tokens, out[i].Layout = slices.Clone(out[i].Tokens), slices.Clone(out[i].Layout)
		slices.SortStableFunc(out[i].Tokens, func(a, b schema.TokenStyle) int { return strings.Compare(a.Property, b.Property) })
		slices.SortStableFunc(out[i].Layout, func(a, b schema.Layout) int { return strings.Compare(a.Property, b.Property) })
	}
	slices.SortStableFunc(out, func(a, b schema.RecipePart) int {
		return cmp.Or(strings.Compare(a.Part, b.Part), strings.Compare(a.State, b.State))
	})
	return out
}

// comparedSection is what the ui-design input of a later session says after the fields of the design u, under a
// heading of Odin's own; "" when there is nothing to say of earlier designs.
func comparedSection(r *run.Run, u schema.UI) (string, error) {
	c, err := compareEarlier(r, u)
	if err != nil || c == nil {
		return "", err
	}
	return "\n### compared_with_earlier_designs\n\n" + c.Markdown(), nil
}
