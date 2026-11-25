//go:build e2e

package tui

import "image/color"

// DraftEscWindow is how close two Esc presses must be to clear a draft, for
// the end-to-end tests. Built only with the e2e tag.
const DraftEscWindow = draftEscWindow

// PaletteColor returns the colour ym draws for a palette role, so the
// end-to-end tests check a role ("yellow") and not a hex value. It is built
// only with the e2e tag. ok is false for a role it doesn't know.
func PaletteColor(role string) (c color.Color, ok bool) {
	switch role {
	case "yellow":
		return cYellow, true
	}

	return nil, false
}
