//go:build e2e

package tui

import "image/color"

// PaletteColor returns the colour ym draws for a palette role, so the
// end-to-end tests check a role ("yellow") and not a hex value. It is built
// only with the e2e tag. ok is false for a role it doesn't know.
func PaletteColor(role string) (c color.Color, ok bool) {
	roles := map[string]color.Color{
		"yellow": cYellow,
	}
	c, ok = roles[role]

	return c, ok
}
