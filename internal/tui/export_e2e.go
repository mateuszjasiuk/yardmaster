//go:build e2e

// What the end-to-end tests read from the tui package. Built only with the
// e2e tag.

package tui

import "image/color"

// DraftEscWindow is how close two Esc presses must be to clear a draft, for
// the end-to-end tests.
const DraftEscWindow = draftEscWindow

// PaletteColor returns the colour ym draws for a palette role, so the
// end-to-end tests check a role ("yellow") and not a hex value. ok is false
// for a role it doesn't know.
func PaletteColor(role string) (c color.Color, ok bool) {
	switch role {
	case "yellow":
		return cYellow, true
	}

	return nil, false
}
