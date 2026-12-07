// Package uimeasure holds the rendered rules of the measured check (change ui-design-quality, spec §4.2) and turns
// what a browser found with them into reasons. The rules are one function a browser evaluates in a drawn prototype
// page (rules.js), the same for every realm: a realm's draw command opens each page at a width, evaluates the
// function with the config Odin gives it, and writes what it returns to a measure.json. This package owns the Go
// side: the config (Config), the bounded reading of the result (Decode), the faults of a screen, each named once
// (Merge), and the reasons a session reads (Reasons). It starts no browser and no sandbox.
package uimeasure

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"slices"
)

// rules is the file a browser evaluates: a header of comments, then the function. The function is a copy of the
// reference's, scripts/ygg-ui-measure.js of ouroboric-dev/ouroboric, and changes only together with it.
//
//go:embed rules.js
var rules []byte

// Rules is the file a realm's draw command evaluates in each drawn page, with a Config as its argument.
func Rules() []byte {
	return slices.Clone(rules)
}

// RulesHash is the SHA-256 of Rules, in hex: what a manifest records of the rules a draw used.
func RulesHash() string {
	h := sha256.Sum256(rules)
	return hex.EncodeToString(h[:])
}

// The rendered rules, by the names the function gives them. The delta's rule of the target height is two here: a
// button or a field (low-target), and a link that stands alone (low-link).
const (
	RuleWiderThanWindow   = "wider-than-window"   // content wider than the window; it names what is widest
	RuleTouchesTheSide    = "touches-the-side"    // text, a picture or a control too near the window's side
	RuleLongLine          = "long-line"           // a paragraph line over the character limit
	RulePressablesTooNear = "pressables-too-near" // two elements a person presses, too near each other
	RuleLowTarget         = "low-target"          // a button or a field lower than the target height
	RuleLowLink           = "low-link"            // a link that stands alone, lower than its least height
	RuleBlocksTouch       = "blocks-touch"        // two blocks of main that follow each other with no space between
)

// ruleOrder is the order of the reference's result, which the faults and the reasons keep.
var ruleOrder = []string{RuleWiderThanWindow, RuleTouchesTheSide, RuleLongLine, RulePressablesTooNear, RuleLowTarget, RuleLowLink, RuleBlocksTouch}
