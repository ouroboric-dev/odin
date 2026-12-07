package uimeasure

import (
	"encoding/json"
	"fmt"
	"math"
)

// Config is what the function reads: the numbers of the rendered rules. It is written as JSON with the function's
// own names (side, pressables, link_height, blocks, line_chars, target), and with static always false, so the
// function's rules of what a prototype holds never run here: Gungnir's prototype check owns those, and their two
// word budgets have no place in this config.
type Config struct {
	Side       float64 // the least pixels between content and the side of the window
	Pressables float64 // the least pixels between two elements a person presses
	LinkHeight float64 // the least height in pixels of a link that stands alone
	Blocks     float64 // the least pixels between two blocks that follow each other
	LineChars  float64 // the most characters of a paragraph line; 0 switches the line rule off
	Target     float64 // the target height of the design system, in pixels
}

// NewConfig is the config of the numbers given, or an error that names the one that is no measure: each is a
// number of zero or more, and the target height is over zero. A line limit of 0 switches the line rule off.
func NewConfig(side, pressables, linkHeight, blocks, lineChars, target float64) (Config, error) {
	c := Config{Side: side, Pressables: pressables, LinkHeight: linkHeight, Blocks: blocks, LineChars: lineChars, Target: target}
	return c, c.check()
}

func (c Config) check() error {
	for _, n := range []struct {
		name  string
		value float64
	}{
		{"the distance from the side", c.Side}, {"the distance between pressables", c.Pressables},
		{"the link height", c.LinkHeight}, {"the distance between blocks", c.Blocks},
		{"the line limit", c.LineChars}, {"the target height", c.Target},
	} {
		if math.IsNaN(n.value) || math.IsInf(n.value, 0) || n.value < 0 {
			return fmt.Errorf("uimeasure: %s is %v, and it is a number of zero or more", n.name, n.value)
		}
	}
	if c.Target == 0 {
		return fmt.Errorf("uimeasure: the target height is 0, and it is over zero: the design input sets it")
	}
	return nil
}

// MarshalJSON writes the config as the function reads it. With no line limit it writes no line_chars: the function
// then compares a line's width with nothing, which is never over, so the line rule finds no fault. A config that
// NewConfig would refuse is not written.
func (c Config) MarshalJSON() ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Side       float64 `json:"side"`
		Pressables float64 `json:"pressables"`
		LinkHeight float64 `json:"link_height"`
		Blocks     float64 `json:"blocks"`
		LineChars  float64 `json:"line_chars,omitempty"`
		Target     float64 `json:"target"`
		Static     bool    `json:"static"`
	}{c.Side, c.Pressables, c.LinkHeight, c.Blocks, c.LineChars, c.Target, false})
}
