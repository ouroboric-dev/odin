package uipage

import (
	"regexp"
	"strings"

	"github.com/ouroboric-dev/odin/internal/design"
)

// The company's icons on a page (change product-icons). A prototype names an icon with an empty <svg data-icon>, and
// the check has made sure the design input holds it. Odin writes the icon's viewBox and shapes into the element, in
// currentColor, and gives it the reference's icon class, which sets its size and colour, without a variant: the icon
// keeps its own fill and stroke. An icon with a label is an image to assistive technology; one without stays hidden.

// iconTag is an <svg> the check wrote empty: every quote and bracket of a value is escaped, so a tag ends at its '>'.
var (
	iconTag   = regexp.MustCompile(`<svg( [^>]*)></svg>`)
	iconName  = regexp.MustCompile(` data-icon="([^"]*)"`)
	iconClass = regexp.MustCompile(` class="([^"]*)"`)
)

// drawIcons writes the company's icon into each <svg data-icon> of body, markup as the check wrote it.
func drawIcons(body string, in *design.Input) string {
	return iconTag.ReplaceAllStringFunc(body, func(tag string) string {
		attrs := iconTag.FindStringSubmatch(tag)[1]
		m := iconName.FindStringSubmatch(attrs)
		if m == nil {
			return tag
		}
		icon, ok := in.Icon(m[1])
		if !ok { // the check refuses a name the set lacks: this is a page of no design input that has it
			return tag
		}
		if c := iconClass.FindStringSubmatch(attrs); c == nil {
			attrs += ` class="ds-icon"`
		} else if !strings.Contains(" "+c[1]+" ", " ds-icon ") {
			attrs = strings.Replace(attrs, c[0], ` class="`+c[1]+` ds-icon"`, 1)
		}
		colour := icon.Attrs
		if !strings.Contains(colour, ` fill="`) {
			colour += ` fill="currentColor"`
		}
		if strings.Contains(attrs, ` aria-label="`) && !strings.Contains(attrs, ` role="`) {
			colour += ` role="img"`
		} else if !strings.Contains(attrs, ` aria-label="`) && !strings.Contains(attrs, ` aria-hidden="`) {
			colour += ` aria-hidden="true"`
		}
		return `<svg` + attrs + ` viewBox="` + icon.ViewBox + `"` + colour + `>` + icon.Shapes + `</svg>`
	})
}
